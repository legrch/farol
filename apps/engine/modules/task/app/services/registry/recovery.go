package registry

// The context kept of a task's conversation is not the registry's. A launch
// asks once that it be recovered, each task then shows what was found, and it is
// removed only for a task that is gone. The close ends both at their waits and
// joins them.

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// ErrRetained: the context of a task that is still here is not removed.
var ErrRetained = failure.New(failure.Refused, "TASK_OPERATION_IN_PROGRESS")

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
	return &contextWork{held: make(chan struct{}, 1), running: map[int]context.CancelFunc{},
		idle: make(chan struct{}), recovering: make(chan struct{}, 1)}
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

func (w *contextWork) seal(ctx context.Context) error {
	w.held <- struct{}{}
	if !w.sealed {
		w.sealed = true
		for _, cancel := range w.running {
			cancel()
		}
		if len(w.running) == 0 {
			close(w.idle)
		}
	}
	<-w.held
	select {
	case <-w.idle:
		return nil
	case <-ctx.Done():
		return errContextsOpen
	}
}

type RecoverContextsCommand struct{}

type RecoverContextsResult struct{ State }

// RecoverContexts has the contexts of the tasks recovered and shows each task
// what was found, then answers the state. It may wait long: the registry is not
// held meanwhile.
func (s *Service) RecoverContexts(ctx context.Context, _ RecoverContextsCommand) (*RecoverContextsResult, error) {
	ctx, done, err := s.contexts.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if s.parts.Contexts == nil {
		return nil, ErrUnready
	}
	select {
	case s.contexts.recovering <- struct{}{}:
		defer func() { <-s.contexts.recovering }()
	case <-ctx.Done():
		return nil, ErrUnavailable
	}
	tasks, loaded := s.inventory()
	found, err := s.parts.Contexts.Recover(ctx, tasks, loaded)
	if err != nil {
		return nil, ErrUnavailable
	}
	for _, id := range tasks {
		// What the file now holds is unknown, and no later change is taken.
		if err := s.show(ctx, id, found); errors.Is(err, ErrUnconfirmed) {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ErrUnavailable
		}
	}
	read, err := s.Read(ctx, ReadQuery{})
	if err != nil {
		return nil, err
	}
	return &RecoverContextsResult{read.State}, nil
}

// inventory names the tasks, and says whether they are all of them: the file
// held them when it was opened, and holds what this run made of them. One whose
// last save is in doubt may hold a task that it does not name.
func (s *Service) inventory() ([]string, bool) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if !s.opened {
		return nil, false
	}
	var ids []string
	for _, task := range s.state.Stored().Tasks {
		ids = append(ids, task.ID)
	}
	return ids, s.whole && !s.fenced
}

// show writes what one task now shows of its context. A write that fails is not
// repeated, and a task removed meanwhile is left alone. A write once begun is
// finished, and none begins after the seal, which joins it.
func (s *Service) show(ctx context.Context, id string, found client.ContextRecovery) error {
	_, err := s.apply(context.WithoutCancel(ctx), change{drained: true, transition: func(r registry.Registry) (registry.Registry, error) {
		if ctx.Err() != nil {
			return r, ErrUnavailable
		}
		task, held := r.Task(id)
		next := registry.ContextSummary{Presence: registry.Cleared}
		switch {
		case !held:
			return r, nil
		case found.Restored:
			if shown, ok := found.Shown[id]; ok {
				next = shown
			}
		case found.Code != "" && task.Context.Presence == registry.Reported:
			next = registry.ContextSummary{Presence: registry.Reported, Epoch: task.Context.Epoch,
				Phase: registry.ContextBlocked, Code: found.Code}
		default:
			return r, nil
		}
		return r.SetContext(id, next)
	}})
	return err
}

type DeleteContextCommand struct{ ID string }

// DeleteContextResult says whether the context is gone.
type DeleteContextResult struct{ Deleted bool }

// DeleteContext removes the context of a task that the registry proves gone.
func (s *Service) DeleteContext(ctx context.Context, cmd DeleteContextCommand) (*DeleteContextResult, error) {
	ctx, done, err := s.contexts.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if err := s.gone(cmd.ID); err != nil {
		return nil, err
	}
	if s.parts.Contexts == nil {
		return &DeleteContextResult{}, nil
	}
	return &DeleteContextResult{Deleted: s.parts.Contexts.Delete(ctx, cmd.ID) == nil}, nil
}

func (s *Service) gone(id string) error {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if !s.opened || s.fenced {
		return ErrUnavailable
	}
	if _, held := s.state.Task(id); held {
		return ErrRetained
	}
	return nil
}

type SealContextsCommand struct{}

type SealContextsResult struct{}

// SealContexts takes no further recovery or removal, ends the waits of those
// under way and joins them. It is safe to repeat.
func (s *Service) SealContexts(ctx context.Context, _ SealContextsCommand) (*SealContextsResult, error) {
	if s == nil {
		return &SealContextsResult{}, nil
	}
	if err := s.contexts.seal(ctx); err != nil {
		return nil, err
	}
	return &SealContextsResult{}, nil
}
