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
	"sync"
	"sync/atomic"

	"github.com/legrch/farol/apps/engine/boot/container"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	publicationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/publication"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	relaydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/relay"
	settingsdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/settings"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	"github.com/legrch/farol/apps/engine/modules/task/contracts/thread"
	taskpublication "github.com/legrch/farol/apps/engine/modules/task/desktop/publication"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// ComputerIngress is one Computer root over the Store, files and clock a test
// gives it: the publication, the read intents, the claim set and the relay.
type ComputerIngress struct {
	effects            sync.Mutex
	approvalProjection sync.RWMutex
	mu                 sync.Mutex
	guard              struct{ mu sync.Mutex }

	root       *publication.Service
	published  *publicationct.Contract
	intents    *intentsvc.Service
	operations *operationsvc.Service
	route      *connectordesktop.Holder
	typed      connectordesktop.Typed

	store               accessrepo.Held
	native              computerstore.Workspace
	clock               computerport.Clock
	peer                wire.Context
	ownerID, computerID string
	taskCurrentSource   taskpublication.Resolver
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
	root.intents, root.route, err = container.ComputerIntents(root.shared(), root.root)
	if err != nil {
		panic(err)
	}
	return root
}

// shared is this root as its owners share it.
func (s *ComputerIngress) shared() rootinfra.Root {
	return rootinfra.Root{Effects: &s.effects, Fence: &s.guard.mu, State: &s.mu, Projection: &s.approvalProjection,
		Store: func() accessrepo.Held { return s.store }, Native: func() computerstore.Workspace { return s.native },
		Clock: s.publicationClock, Identity: s.publicationIdentity, Claim: s.claim}
}

// publishOver gives the root its publication service over held.
func (s *ComputerIngress) publishOver(held rootinfra.Root) (err error) {
	s.root, s.operations, err = container.ComputerPublication(held)
	s.published = publicationct.New(s.root)
	return err
}

func (s *ComputerIngress) claim(operation string) error {
	_, err := s.operations.Claim(context.Background(), operationsvc.ClaimCommand{OperationID: operation})
	return err
}

func (s *ComputerIngress) publicationIdentity() computerrepo.PublicationIdentity {
	return computerrepo.PublicationIdentity{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.ownerID, ComputerID: s.computerID}
}

func (s *ComputerIngress) publicationClock() computerport.Clock {
	return cmp.Or(s.clock, computerport.Clock(accessrepo.Clock{}))
}

func (s *ComputerIngress) freezeForRetirement(ctx context.Context) error {
	_, err := s.root.Freeze(ctx, publication.FreezeCommand{})
	return err
}

func (s *ComputerIngress) Methods() map[string]envelope.Method {
	return container.ComputerMethods(s.shared(), s.root, s.route, s.typed, nil)
}

func (s *ComputerIngress) publisher() settingsdesktop.Publisher {
	return container.SettingsPublisher(s.shared(), s.root, s.taskCurrentSource)
}

// Publish publishes the owner's approval at this root.
func (s *ComputerIngress) Publish(ctx context.Context, operation string, in wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error) {
	return s.publisher().Publish(ctx, operation, in)
}

// Deactivate withdraws the owner's authority at this root.
func (s *ComputerIngress) Deactivate(ctx context.Context, operation string) (*wire.ComputerAuthorityDeactivateResponse, error) {
	return s.publisher().Deactivate(ctx, operation)
}

// contract is this root's publication as Task reads it; no root has none.
func (s *ComputerIngress) contract() *publicationct.Contract {
	if s == nil {
		return nil
	}
	return s.published
}

func newChatComputerIngress(chat *container.ChatIngress, computer *ComputerIngress, mutations computercapability.RelayMutations) (*relaydesktop.Adapter, error) {
	if computer == nil {
		computer = &ComputerIngress{}
	}
	return container.ChatComputer(chat, computer.shared(), computer.root, computer.intents, mutations)
}

// NewChatComputerIngress is the join that can only read.
func NewChatComputerIngress(chat *container.ChatIngress, computer *ComputerIngress) (*relaydesktop.Adapter, error) {
	return newChatComputerIngress(chat, computer, computercapability.RelayMutations{})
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
}

func newTaskProfile(peer wire.Context, owner string, chat *container.ChatIngress, journal repo.AdmissionJournal, closeJournal func() error, clients *codexclient.ProfileClients) *TaskProfile {
	p := &TaskProfile{peer: peer, owner: owner, chat: chat, journal: &taskrepo.Profile{Journal: journal, Retire: closeJournal}, clients: clients}
	p.serve(container.TaskLifetime(peer, owner, chat, p.journal, clients, &p.gate, &p.closed))
	return p
}

// serve makes lifetime the one this profile serves.
func (p *TaskProfile) serve(lifetime *profilesvc.Service) {
	p.lifetime, p.TaskProfile = lifetime, container.NewTaskProfile(lifetime, p.chat, p.journal)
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
