package registry

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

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
		return nil, errUnready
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
		if err := s.show(ctx, id, found); errors.Is(err, errUnconfirmed) {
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
func (s *Service) show(ctx context.Context, id string, found capability.ContextRecovery) error {
	_, err := s.apply(context.WithoutCancel(ctx), change{drained: true, transition: func(r conversation.Registry) (conversation.Registry, error) {
		if ctx.Err() != nil {
			return r, ErrUnavailable
		}
		task, held := r.Tab(id)
		next := conversation.ContextSummary{Presence: conversation.Cleared}
		switch {
		case !held:
			return r, nil
		case found.Restored:
			if shown, ok := found.Shown[id]; ok {
				next = shown
			}
		case found.Code != "" && task.Context.Presence == conversation.Reported:
			next = conversation.ContextSummary{Presence: conversation.Reported, Epoch: task.Context.Epoch,
				Phase: conversation.ContextBlocked, Code: found.Code}
		default:
			return r, nil
		}
		return r.SetContext(id, next)
	}})
	return err
}
