// Package registry is the one owner of the live tasks, the ChatGPT tabs. It
// holds the committed state in memory and applies one change at a time: the
// domain gives the next state, the repository stores it, and only then is it
// the state the service answers with. Nothing touches the disk before Open, and
// from Open to Close the service is the one owner of the stored tasks.
package registry

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Deps are a Service's ports.
type Deps struct {
	// Repository and Lease are both absent in a run that has no state directory.
	Repository repoport.Registry
	Lease      clientport.Lease
	Setup      peerport.TaskSetup
	Now        func() time.Time
	IDs        clientport.IDs
	Log        clientport.Log
	// Gate serializes. Production supplies a mutex.
	// Gate is held by one change from its check to its commit, its lease and its
	// save included, so that changes do not overlap and Drain waits for the
	// running one. The lease does not wait long for another holder.
	Gate gate.Gate
	// Contexts is what is kept of the tasks' conversations. Without it none is
	// recovered or removed.
	Contexts capabilityport.Contexts
}

// Service owns the live tasks of one run. Its gate guards all of its fields.
type Service struct {
	parts Deps
	// held is the ownership of the stored tasks, from Open to Close.
	held  repoport.Owned
	state conversation.Registry
	// stored is what the file holds, nil while there is none.
	stored   *conversation.Stored
	opened   bool
	fenced   bool
	draining bool
	closed   bool
	// whole says that the file held the tasks when it was opened. One that was
	// never written may stand for a lost one, and what this run adds to it does
	// not make it name the tasks of earlier ones.
	whole bool
	// tickets has the latest Cancel of each task. They are never stored.
	tickets map[string]issued
	// contexts is the recoveries and removals of contexts under way.
	contexts *contextWork
}

// issued is a Cancel's ticket under the name the caller holds it by.
type issued struct {
	name   string
	ticket turn.Ticket
}

// New is inert.
func New(parts Deps) *Service {
	return &Service{
		parts:    parts,
		tickets:  map[string]issued{},
		contexts: newContextWork(),
	}
}

func (s *Service) ready(ctx context.Context) bool {
	return s.parts.Setup.TaskReady(ctx)
}

// Task is a live task with its stored conversation address, which the next run
// needs to open the task again.
type Task struct {
	conversation.Live
	ConversationURL string
}

// State is every live task in its published order.
type State struct {
	Revision uint64
	Tasks    []Task
}

// Change is what one change leaves: the revision, and the task it was about,
// absent once that task is closed.
type Change struct {
	Revision uint64
	Task     *Task
}

func view(state conversation.Registry) State {
	live, stored := state.Live(), state.Stored().Tasks
	tasks := make([]Task, len(live))
	for i := range live {
		tasks[i] = Task{
			Live:            live[i],
			ConversationURL: stored[i].ConversationURL,
		}
	}
	return State{
		Revision: state.Revision(),
		Tasks:    tasks,
	}
}

func changed(state conversation.Registry, id string) Change {
	result := Change{Revision: state.Revision()}
	for _, task := range view(state).Tasks {
		if task.ID == id {
			result.Task = &task
		}
	}
	return result
}

// The refusals this service decides; the rules of a change refuse with the
// domain's errors. The codes are the desktop app's own words where it has one.
var (
	// ErrUnavailable: the change needs a state that is not open, can no longer be
	// changed or was not saved. Nothing changed.
	ErrUnavailable = failure.New(failure.Refused, "TASK_STATE_UNAVAILABLE")
	// errUnready: Open has no state directory, or cannot read what it holds.
	errUnready = failure.New(failure.Unavailable, "TASK_STATE_UNAVAILABLE")
	// errExcluded: another process holds the admission lease or took it over.
	errExcluded = failure.New(failure.Refused, "TASK_ROUTE_UNAVAILABLE")
	// errIdentity: an identity the caller brought cannot be a task's, or cannot
	// be carried back as it is.
	errIdentity = failure.New(failure.Refused, "TASK_IDENTITY_INVALID")
	// errDraining: the service was drained and takes no new work.
	errDraining = failure.New(failure.Refused, "TASK_OPERATION_IN_PROGRESS")
	// errUnconfirmed: the change may be stored. It is not published, and no later
	// change is taken until a restart reads the file.
	errUnconfirmed = failure.New(failure.Unknown, "TASK_STATE_UNCONFIRMED")
)

// The context kept of a task's conversation is not the registry's. A launch
// asks once that it be recovered, each task then shows what was found, and it is
// removed only for a task that is gone. The close ends both at their waits and
// joins them.

// errContextsOpen: a recovery or a removal has not returned and may still write.
var errContextsOpen = errors.New("context_session_close_unconfirmed")

// contextWork is the recoveries and removals under way.
type contextWork struct {
	// held guards the fields below it.
	held    chan struct{}
	sealed  bool
	next    int
	running map[int]context.CancelFunc
	idle    chan struct{}
	// recovering is held by the one recovery: a later call answers after it.
	recovering chan struct{}
}

func newContextWork() *contextWork {
	return &contextWork{
		held:       make(chan struct{}, 1),
		running:    map[int]context.CancelFunc{},
		idle:       make(chan struct{}),
		recovering: make(chan struct{}, 1),
	}
}

// enter begins one call, whose context the seal ends too. None begins after it.
func (w *contextWork) enter(ctx context.Context) (context.Context, func(), error) {
	w.held <- struct{}{}
	defer func() { <-w.held }()
	if w.sealed {
		return nil, nil, ErrUnavailable
	}
	ctx, cancel := context.WithCancel(ctx)
	w.next++
	id := w.next
	w.running[id] = cancel
	return ctx, func() {
		cancel()
		w.held <- struct{}{}
		defer func() { <-w.held }()
		delete(w.running, id)
		if w.sealed && len(w.running) == 0 {
			close(w.idle)
		}
	}, nil
}

// change is one transition of the state and what it needs to be made.
type change struct {
	// leased holds the promotion lease from before the save to after it.
	leased bool
	// drained: the change is still taken after Drain.
	drained    bool
	transition func(conversation.Registry) (conversation.Registry, error)
	// committed runs, if given, once the next state is the state, before another
	// change can see it.
	committed func()
}

// admitted refuses a change before it takes or creates anything. The gate is
// held.
func (s *Service) admitted(c change) error {
	switch {
	case !s.opened, s.fenced:
		return ErrUnavailable
	case s.draining && !c.drained:
		return errDraining
	}
	return nil
}

// apply makes one change: the next state from the domain, then the save, and
// only then the state. It answers with the state the change left.
func (s *Service) apply(ctx context.Context, c change) (conversation.Registry, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	var none conversation.Registry
	if err := s.admitted(c); err != nil {
		return none, err
	}
	var hold clientport.Hold
	if c.leased {
		acquireResult, err := s.parts.Lease.Acquire(ctx)
		if err != nil {
			return none, ErrUnavailable
		}
		held, busy := acquireResult.Hold, acquireResult.Busy
		if busy {
			return none, errExcluded
		}
		defer s.release(held)
		hold = held
	}
	next, err := c.transition(s.state)
	if err != nil {
		return none, err
	}
	stored := next.Stored()
	if !portable(stored) {
		return none, errIdentity
	}
	// A transition that leaves the file as it is has nothing to save.
	if !same(stored, s.state.Stored()) {
		if err := s.write(ctx, stored, hold); err != nil {
			return none, err
		}
	}
	s.state = next
	if c.committed != nil {
		c.committed()
	}
	return next, nil
}

// release gives the lease up. A failure here comes after the save was answered,
// so it cannot change that answer.
func (s *Service) release(hold clientport.Hold) {
	if err := hold.Release(); err != nil {
		s.parts.Log.Println("live task lease release failed")
	}
}

// write makes the file hold next. It returns nil only when that is proven, and
// errUnconfirmed only after fencing the service. The gate is held, and hold is
// nil for a change that takes no lease.
func (s *Service) write(ctx context.Context, next conversation.Stored, hold clientport.Hold) error {
	err := s.held.SaveRegistry(ctx, repoport.SaveRegistryParams{
		State: next,
		At:    s.parts.Now(),
		Hold:  hold,
	})
	switch {
	case err == nil:
	case errors.Is(err, repoport.ErrRegistryUnsaved) && !errors.Is(err, repoport.ErrRegistryUnknown):
		if errors.Is(err, clientport.ErrLeaseLost) {
			return errExcluded
		}
		return ErrUnavailable
	default:
		// A caller that gave up does not make the file less readable.
		if err := s.confirm(context.WithoutCancel(ctx), next); err != nil {
			return err
		}
	}
	s.stored = &next
	return nil
}

// confirm asks the repository once what a save of unknown outcome left. Only a
// durable new state or the old one settles it: anything else, a new state that
// is visible and not durable among it, fences the service.
func (s *Service) confirm(ctx context.Context, next conversation.Stored) error {
	err := s.held.ConfirmRegistry(ctx, repoport.ConfirmRegistryParams{
		Next:     next,
		Previous: s.stored,
	})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, repoport.ErrRegistryUnsaved) && !errors.Is(err, repoport.ErrRegistryUnknown):
		return ErrUnavailable
	}
	s.fenced = true
	return errUnconfirmed
}

// portable reports that every identity of the state can be answered with.
func portable(state conversation.Stored) bool {
	return !slices.ContainsFunc(state.Tasks, func(t conversation.Tab) bool { return !t.Portable() })
}

func same(a, b conversation.Stored) bool {
	return a.Revision == b.Revision && slices.Equal(a.Tasks, b.Tasks)
}

// A command about a task names it by its identity and by TurnID, which its
// admission answered with.

// admission refuses a command about an admission that is not the live one.
func admission(r conversation.Registry, id, turnID string) error {
	task, found := r.Tab(id)
	switch {
	case !found:
		return domain.ErrConversationMissing
	case task.TurnID != turnID:
		return domain.ErrStale
	}
	return nil
}

// of makes a transition of one admission only.
func of(id, turnID string, next func(conversation.Registry) (conversation.Registry, error)) func(conversation.Registry) (conversation.Registry, error) {
	return func(r conversation.Registry) (conversation.Registry, error) {
		if err := admission(r, id, turnID); err != nil {
			return r, err
		}
		return next(r)
	}
}
