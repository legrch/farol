// Package task_test holds what Task, Chat and Computer do together, over
// scripted journals, stores, browsers and providers.
//
// The owners are bound by the functions that apps/engine/boot/container binds the
// product's with. This file only holds what the storage of one profile holds in
// the product, so that a test can replace a double or take a lock.
package task_test

import (
	"cmp"
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/boot/container"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	documentpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	publicationrules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	profilecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/profile"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	parentpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	taskchild "github.com/legrch/farol/apps/engine/modules/task/infra/repos/child"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/mapping"
)

// ComputerIngress is one Computer root over the Store, files and clock a test
// gives it: the publication, the read intents and the claim set.
type ComputerIngress struct {
	effects            sync.Mutex
	approvalProjection sync.RWMutex
	mu                 sync.Mutex
	guard              struct{ mu sync.Mutex }

	root       *publication.Capability
	published  *publicationct.Contract
	intents    *intentsvc.Service
	operations *claimcap.Capability
	claimLog   claimLog
	route      *execution.Holder
	typed      workspacerpc.Typed

	store               accessrepo.Held
	native              computerstore.Files
	clock               computerport.Clock
	approvals           documentpeer.IntentClock
	peer                wire.Context
	ownerID, computerID string
	taskCurrentSource   publicationpeer.Resolver
}

// withClaims gives a literal root its services over its own gates.
func withClaims(root *ComputerIngress) *ComputerIngress {
	if err := root.publishOver(root.shared()); err != nil {
		panic(err)
	}
	var err error
	root.typed, err = bind.TypedCalls()
	if err != nil {
		panic(err)
	}
	root.intents, root.route, err = container.ComputerIntents(root.shared(), root.root, func() *claimcap.Capability { return root.operations })
	if err != nil {
		panic(err)
	}
	return root
}

// shared is this root as its owners share it.
func (s *ComputerIngress) shared() rootinfra.Root {
	return rootinfra.Root{Effects: &s.effects, Fence: &s.guard.mu, State: &s.mu, Projection: &s.approvalProjection,
		Store: func() accessrepo.Held { return s.store }, Native: func() computerstore.Files { return s.native },
		Clock: s.publicationClock, Approvals: s.approvalClock, Identity: s.publicationIdentity, Claim: s.claim}
}

// publishOver gives the root its publication service over held.
func (s *ComputerIngress) publishOver(held rootinfra.Root) (err error) {
	s.root, s.operations, err = container.ComputerPublication(held)
	s.published = publicationct.New(s.root)
	return err
}

// claim is the claim function composition hands to the root's owners; it keeps
// what it claimed.
func (s *ComputerIngress) claim(operation string) error {
	_, err := s.operations.Claim(context.Background(), claimcap.ClaimCommand{OperationID: operation})
	if err == nil {
		s.claimLog.add(operation)
	}
	return err
}

func (s *ComputerIngress) publicationIdentity() authority.PublicationIdentity {
	return authority.PublicationIdentity{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.ownerID, ComputerID: s.computerID}
}

func (s *ComputerIngress) publicationClock() computerport.Clock {
	return cmp.Or(s.clock, computerport.Clock(accessrepo.Clock{}))
}

// approvalClock is the clock of the account approvals, the system's when none
// was selected.
func (s *ComputerIngress) approvalClock() documentpeer.IntentClock {
	return cmp.Or(s.approvals, documentpeer.IntentClock(systemclock.System{}))
}

func (s *ComputerIngress) freezeForRetirement(ctx context.Context) error {
	return s.root.Freeze(ctx)
}

func (s *ComputerIngress) Methods() map[string]envelope.Method {
	return container.ComputerMethods(s.shared(), s.route, s.typed)
}

// withdrawn is what one withdrawal left at this root, as a publication over it
// names it.
type withdrawn struct{ Fence, StoreRevision string }

// Deactivate withdraws the owner's authority at this root.
func (s *ComputerIngress) Deactivate(ctx context.Context, operation string) (*withdrawn, error) {
	fence, revision, err := s.root.Deactivate(ctx, operation)
	if err != nil {
		return nil, err
	}
	return &withdrawn{Fence: strconv.FormatUint(fence, 10), StoreRevision: strconv.FormatUint(revision, 10)}, nil
}

// publishing is one publication of these tests, in the engine's own values.
type publishing struct {
	withdrawn
	SettingsRevision string
	Approval         authority.Approval
	Facts            *documentpeer.DocumentFacts
	Renewable        bool
}

// Publish publishes an approval at this root, with what Task derives from its
// facts, and answers with the receipt a window is shown.
func (s *ComputerIngress) Publish(ctx context.Context, operation string, in publishing) (*wire.ComputerAuthorityPublication, error) {
	prepare := func(ctx context.Context) (*publicationrules.Prepared, error) {
		carried, err := container.TaskCarrier(s.peer.ProfileId, s.taskCurrentSource).Carry(ctx, in.Facts, in.Approval)
		if err != nil {
			return nil, err
		}
		return &publicationrules.Prepared{Approval: in.Approval, Task: carried, Fence: in.Fence, ExpectedRevision: in.StoreRevision,
			SettingsRevision: in.SettingsRevision, Renewable: in.Renewable}, nil
	}
	out, err := s.root.Publish(ctx, operation, prepare)
	if err != nil {
		return nil, err
	}
	receipt := mapping.PublicationToWire(out)
	return &receipt, nil
}

// contract is this root's publication as Task reads it; no root has none.
func (s *ComputerIngress) contract() *publicationct.Contract {
	if s == nil {
		return nil
	}
	return s.published
}

// shareChat gives the read intents of computer the Chat host, as a start does.
func shareChat(chat *container.ChatIngress, computer *ComputerIngress) error {
	return container.ShareChat(chat, computer.shared(), computer.intents)
}

// TaskProfile is the product's profile beside the journal, clients and lifetime
// that a test gave it.
type TaskProfile struct {
	capability.Profile
	gate     sync.Mutex
	closed   atomic.Bool
	peer     wire.Context
	owner    string
	chat     *container.ChatIngress
	journal  *taskrepo.Profile
	clients  *codexclient.ProfileClients
	owners   map[string]repo.ProfileOwner
	routes   map[task.CurrentBinding]*taskrepo.Route
	original clientport.ProfileClient
	// opened counts the clients that the lifetime asked for.
	opened int
	// build composes each turn over a client, so that a test can wrap either.
	build handoffBuild
}

// Observe the fixture's own factories without exposing handles through inspection.
type observedJournal struct {
	repo.ProfileJournal
	profile *TaskProfile
}

func (j observedJournal) Owner(id string) (repo.ProfileOwner, error) {
	owner, err := j.ProfileJournal.Owner(id)
	if err != nil {
		return nil, err
	}
	j.profile.owners[id] = owner
	return observedOwner{owner, j.profile}, nil
}

type observedOwner struct {
	repo.ProfileOwner
	profile *TaskProfile
}

func (o observedOwner) Select(scope task.CurrentBinding) (repo.SelectedJournal, error) {
	route, err := o.ProfileOwner.Select(scope)
	if err == nil {
		o.profile.routes[scope], _ = route.(*taskrepo.Route)
	}
	return route, err
}

type observedClients struct{ profile *TaskProfile }

func (o observedClients) Open(selection clientport.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (clientport.ProfileClient, error) {
	client, err := o.profile.clients.Open(selection, grant, dispatch)
	o.profile.original = client
	o.profile.opened++
	return client, err
}

func newTaskProfile(peer wire.Context, owner string, chat *container.ChatIngress, journal repo.AdmissionJournal, closeJournal func() error, clients *codexclient.ProfileClients) *TaskProfile {
	p := &TaskProfile{peer: peer, owner: owner, chat: chat, journal: &taskrepo.Profile{Journal: journal, Retire: closeJournal}, clients: clients}
	p.owners = make(map[string]repo.ProfileOwner)
	p.routes = make(map[task.CurrentBinding]*taskrepo.Route)
	turns, err := turn.New(intent.Fingerprint, providerclient.NewProgress, budget.New(time.Now, context.WithDeadline))
	if err != nil {
		panic(err)
	}
	p.build = turns.Build
	p.Profile, err = profilecap.New(profilecap.Dependencies{OwnerID: owner, ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration,
		Bound:   func() bool { return parentpeer.Bound(peer, owner, chat, envelope.ValidateValue, envelope.ValidID) },
		Journal: observedJournal{p.journal, p}, Clients: observedClients{p}, Gate: &p.gate, Closed: &p.closed,
		Turns: handoffBuild(func(route repo.SelectedJournal, over clientport.ProfileClient, authority peerport.Authority, effects bool) (capability.HandoffTurn, error) {
			return p.build(route, over, authority, effects)
		}),
		NewFlag: func() clientport.ProfileFlag { return &atomic.Bool{} },
		Missing: taskchild.Missing})
	if err != nil {
		panic(err)
	}
	return p
}
