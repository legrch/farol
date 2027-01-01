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
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	computerclientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerpeerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	publicationapi "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/profile"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	taskclientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	taskpeerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/infra/repos/child"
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

	root       *publicationcap.Capability
	published  *publicationapi.Server
	intents    *intent.Service
	operations *claim.Capability
	claimLog   claimLog
	route      *execution.Holder
	typed      workspacerpc.Typed

	store               access.Held
	native              computerclientport.Files
	clock               clock.Clock
	approvals           computerpeerport.IntentClock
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
	root.typed, err = container.TypedCalls()
	if err != nil {
		panic(err)
	}
	root.intents, root.route, err = container.ComputerIntents(root.shared(), root.root, func() *claim.Capability { return root.operations })
	if err != nil {
		panic(err)
	}
	return root
}

// shared is this root as its owners share it.
func (s *ComputerIngress) shared() access.Root {
	return access.Root{Effects: &s.effects, Fence: &s.guard.mu, State: &s.mu, Projection: &s.approvalProjection,
		Store: func() access.Held { return s.store }, Native: func() computerclientport.Files { return s.native },
		Clock: s.publicationClock, Approvals: s.approvalClock, Identity: s.publicationIdentity, Claim: s.claim}
}

// publishOver gives the root its publication service over held.
func (s *ComputerIngress) publishOver(held access.Root) (err error) {
	s.root, s.operations, err = container.ComputerPublication(held)
	s.published = publicationapi.New(s.root)
	return err
}

// claim is the claim function composition hands to the root's owners; it keeps
// what it claimed.
func (s *ComputerIngress) claim(operation string) error {
	_, err := s.operations.Claim(context.Background(), claim.ClaimCommand{OperationID: operation})
	if err == nil {
		s.claimLog.add(operation)
	}
	return err
}

func (s *ComputerIngress) publicationIdentity() authority.PublicationIdentity {
	return authority.PublicationIdentity{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.ownerID, ComputerID: s.computerID}
}

func (s *ComputerIngress) publicationClock() clock.Clock {
	return cmp.Or(s.clock, clock.Clock(access.Clock{}))
}

// approvalClock is the clock of the account approvals, the system's when none
// was selected.
func (s *ComputerIngress) approvalClock() computerpeerport.IntentClock {
	return cmp.Or(s.approvals, computerpeerport.IntentClock(systemclock.System{}))
}

func (s *ComputerIngress) freezeForRetirement(ctx context.Context) error {
	return s.root.Freeze(ctx)
}

func (s *ComputerIngress) Methods() map[string]envelope.Method {
	service := workspace.New(workspace.Deps{Clock: access.Clock{}, Route: s.route.Selected})
	return container.ComputerMethods(s.shared(), service, s.typed)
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
	Facts            *computerpeerport.DocumentFacts
	Renewable        bool
}

// Publish publishes an approval at this root, with what Task derives from its
// facts, and answers with the receipt a window is shown.
func (s *ComputerIngress) Publish(ctx context.Context, operation string, in publishing) (*wire.ComputerAuthorityPublication, error) {
	prepare := func(ctx context.Context) (*publication.Prepared, error) {
		carried, err := container.TaskCarrier(s.peer.ProfileId, s.taskCurrentSource).Carry(ctx, in.Facts, in.Approval)
		if err != nil {
			return nil, err
		}
		return &publication.Prepared{Approval: in.Approval, Task: carried, Fence: in.Fence, ExpectedRevision: in.StoreRevision,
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
func (s *ComputerIngress) contract() *publicationapi.Server {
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
	journal  *admission.Profile
	clients  *codex.ProfileClients
	owners   map[string]capability.ProfileOwner
	routes   map[task.CurrentBinding]*admission.Route
	original taskclientport.ProfileClient
	// opened counts the clients that the lifetime asked for.
	opened int
	// build composes each turn over a client, so that a test can wrap either.
	build handoffBuild
}

// Observe the fixture's own factories without exposing handles through inspection.
type observedJournal struct {
	capability.ProfileJournal
	profile *TaskProfile
}

func (j observedJournal) Owner(id string) (capability.ProfileOwner, error) {
	owner, err := j.ProfileJournal.Owner(id)
	if err != nil {
		return nil, err
	}
	j.profile.owners[id] = owner
	return observedOwner{owner, j.profile}, nil
}

type observedOwner struct {
	capability.ProfileOwner
	profile *TaskProfile
}

func (o observedOwner) Select(scope task.CurrentBinding) (capability.SelectedJournal, error) {
	route, err := o.ProfileOwner.Select(scope)
	if err == nil {
		o.profile.routes[scope], _ = route.(*admission.Route)
	}
	return route, err
}

type observedClients struct{ profile *TaskProfile }

func (o observedClients) Open(selection taskclientport.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (taskclientport.ProfileClient, error) {
	client, err := o.profile.clients.Open(selection, grant, dispatch)
	o.profile.original = client
	o.profile.opened++
	return client, err
}

func newTaskProfile(peer wire.Context, owner string, chat *container.ChatIngress, journal repo.AdmissionJournal, closeJournal func() error, clients *codex.ProfileClients) *TaskProfile {
	p := &TaskProfile{peer: peer, owner: owner, chat: chat, journal: &admission.Profile{Journal: journal, Retire: closeJournal, NewStanding: func() taskclientport.AdmissionStanding { return &atomic.Pointer[task.Standing]{} }}, clients: clients}
	p.owners = make(map[string]capability.ProfileOwner)
	p.routes = make(map[task.CurrentBinding]*admission.Route)
	turns, err := turn.New(provider.NewProgress, budget.New(time.Now, context.WithDeadline))
	if err != nil {
		panic(err)
	}
	p.build = turns.Build
	p.Profile, err = profile.New(profile.Deps{OwnerID: owner, ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration,
		Bound:   func() bool { return parent.Bound(peer, owner, chat, envelope.ValidateValue, envelope.ValidID) },
		Journal: observedJournal{p.journal, p}, Clients: observedClients{p}, Gate: &p.gate, Closed: &p.closed,
		Turns: handoffBuild(func(route capability.SelectedJournal, over taskclientport.ProfileClient, auth taskpeerport.Authority, effects bool) (capability.HandoffTurn, error) {
			return p.build(route, over, auth, effects)
		}),
		NewFlag: func() taskclientport.ProfileFlag { return &atomic.Bool{} },
		Missing: child.Missing})
	if err != nil {
		panic(err)
	}
	return p
}

// ownChatHost is the Chat host of this root's own profile, backend and owner.
func (s *ComputerIngress) ownChatHost() intent.ChatHost {
	id := s.publicationIdentity()
	return intent.ChatHost{ProfileID: id.ProfileID, BackendGeneration: id.BackendGeneration, Owner: id.OwnerID}
}
