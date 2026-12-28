// Package profile owns Task's backend lifetime: one journal owner per Task ID,
// the original lazy provider clients, turn selection, the dispatch recheck and
// the ordered close. It composes existing owners and holds no lifecycle engine,
// admission epoch producer, account qualification, reconnect or recovery policy.
package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const (
	maxRoutes = 4096
	maxTasks  = 1024
)

// Dependencies are the lifetime's ports and the trusted identity it serves.
type Dependencies struct {
	OwnerID, ProfileID, BackendGeneration string
	// Bound reports that composition still joins this owner, backend and Chat.
	Bound   func() bool
	Journal repo.ProfileJournal
	Clients clientport.ProfileClients
	Chats   peer.ProfileChats
	Gate    clientport.ProfileGate
	Closed  clientport.ProfileFlag
	// Missing reports an absent port, a typed nil included.
	Missing func(any) bool
	// Refuse and Classify express refusals in the composition's vocabulary.
	Refuse   func(code string) error
	Classify func(error) error
}

// Service retains what one lifetime selected. Retained state is written only
// while holding the gate, and the gate is never held across authority, clock,
// verifier, parent or provider calls.
type Service struct {
	d         Dependencies
	tasks     map[string]*owned
	clients   map[clientport.ProfileClient]string
	routes    []repo.SelectedJournal
	read      *slot
	closeDone chan struct{}
	closeErr  error
	// unclosed keeps the failed closes of clients that were never registered,
	// for Close to report with the others.
	unclosed []error
	// callers are the checks of the handoff operations in flight, turnstile lets
	// one of their changes in at a time, and observer is their one reading client.
	callers   map[string]capability.HandoffCaller
	turnstile chan struct{}
	// evidence holds the one read of a turn's evidence in flight.
	evidence chan struct{}
	observer observer
}

type owned struct {
	owner     repo.ProfileOwner
	selection clientport.ProfileSelection
	parent    task.Parent
	client    clientport.ProfileClient
	turns     map[task.CurrentBinding]turn
	// served is set for a task that no Chat turn started, and only then.
	served *served
}

type turn struct {
	route      repo.SelectedJournal
	authority  authority
	control    any
	chatHandle string
}

// New is inert: it opens no journal, client or Chat turn.
func New(d Dependencies) *Service {
	return &Service{d: d, tasks: make(map[string]*owned), clients: make(map[clientport.ProfileClient]string), closeDone: make(chan struct{}),
		callers: make(map[string]capability.HandoffCaller), turnstile: make(chan struct{}, 1), evidence: make(chan struct{}, 1)}
}

// own reports that a publication of this origin belongs to this lifetime.
func (s *Service) own(origin codex.ProfileOrigin) bool {
	return origin != (codex.ProfileOrigin{}) && origin == codex.ProfileOrigin{ProfileID: s.d.ProfileID, BackendGeneration: s.d.BackendGeneration, OwnerID: s.d.OwnerID}
}

type AvailableQuery struct{}

type AvailableResult struct{}

// Available lets a surface refuse a closed lifetime.
func (s *Service) Available(ctx context.Context, _ AvailableQuery) (*AvailableResult, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	return &AvailableResult{}, nil
}

func (s *Service) available(ctx context.Context) error {
	if s == nil || ctx == nil || ctx.Err() != nil {
		return task.ErrUnavailable
	}
	if s.d.Closed.Load() {
		return task.ErrUnavailable
	}
	return nil
}
