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

	"github.com/legrch/farol/apps/engine/boot/container"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	documentpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	publicationrules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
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

	root       *publication.Service
	published  *publicationct.Contract
	intents    *intentsvc.Service
	operations *claimcap.Capability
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
	root.typed, err = container.TypedCalls()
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
	s.published = publicationct.New(publication.Borrow(s.root))
	return err
}

func (s *ComputerIngress) claim(operation string) error {
	_, err := s.operations.Claim(context.Background(), claimcap.ClaimCommand{OperationID: operation})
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
	_, err := s.root.Freeze(ctx, publication.FreezeCommand{})
	return err
}

func (s *ComputerIngress) Methods() map[string]envelope.Method {
	return container.ComputerMethods(s.shared(), s.route, s.typed)
}

// withdrawn is what one withdrawal left at this root, as a publication over it
// names it.
type withdrawn struct{ Fence, StoreRevision string }

// Deactivate withdraws the owner's authority at this root.
func (s *ComputerIngress) Deactivate(ctx context.Context, operation string) (*withdrawn, error) {
	out, err := s.root.Deactivate(ctx, publication.DeactivateCommand{OperationID: operation})
	if err != nil {
		return nil, err
	}
	return &withdrawn{Fence: strconv.FormatUint(out.Fence, 10), StoreRevision: strconv.FormatUint(out.StoreRevision, 10)}, nil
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
	publisher := publication.Publisher{Root: s.root, Prepare: func(ctx context.Context) (*publicationrules.Prepared, error) {
		carried, err := container.TaskCarrier(s.peer.ProfileId, s.taskCurrentSource).Carry(ctx, in.Facts, in.Approval)
		if err != nil {
			return nil, err
		}
		return &publicationrules.Prepared{Approval: in.Approval, Task: carried, Fence: in.Fence, ExpectedRevision: in.StoreRevision,
			SettingsRevision: in.SettingsRevision, Renewable: in.Renewable}, nil
	}}
	out, err := publisher.Publish(ctx, publication.PublishCommand{OperationID: operation})
	if err != nil {
		return nil, err
	}
	receipt := mapping.PublicationToWire(out.Publication)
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
	*container.TaskProfile
	lifetime *profilesvc.Service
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
		o.profile.routes[scope] = taskrepo.ProfileRoute(route)
	}
	return route, err
}

type observedClients struct{ profile *TaskProfile }

func (o observedClients) Open(selection clientport.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (clientport.ProfileClient, error) {
	client, err := o.profile.clients.Open(selection, grant, dispatch)
	o.profile.original = client
	return client, err
}

func newTaskProfile(peer wire.Context, owner string, chat *container.ChatIngress, journal repo.AdmissionJournal, closeJournal func() error, clients *codexclient.ProfileClients) *TaskProfile {
	p := &TaskProfile{peer: peer, owner: owner, chat: chat, journal: &taskrepo.Profile{Journal: journal, Retire: closeJournal}, clients: clients}
	p.owners = make(map[string]repo.ProfileOwner)
	p.routes = make(map[task.CurrentBinding]*taskrepo.Route)
	p.serve(container.TaskLifetime(peer, owner, chat, observedJournal{p.journal, p}, observedClients{p}, &p.gate, &p.closed))
	return p
}

// serve makes lifetime the one this profile serves.
func (p *TaskProfile) serve(lifetime *profilesvc.Service) {
	p.lifetime, p.TaskProfile = lifetime, container.NewTaskProfile(lifetime, p.journal)
}

// product is the profile as the product holds it; no profile has none.
func (p *TaskProfile) product() *container.TaskProfile {
	if p == nil {
		return nil
	}
	return p.TaskProfile
}

// codexReads is the selected Codex read as one backend holds it.
type codexReads struct{ read *selection.Service }

// ReadSelectedCodex asks the selected read.
func (r *codexReads) ReadSelectedCodex(ctx context.Context, request thread.Request) (*thread.Response, error) {
	return thread.New(r.read).Read(ctx, request)
}

func (r *codexReads) closeCodexRead() error {
	_, err := r.read.Close(context.Background(), selection.CloseCommand{})
	return err
}
