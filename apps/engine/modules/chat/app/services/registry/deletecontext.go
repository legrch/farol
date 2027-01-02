package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

type DeleteContextCommand struct {
	ID string
}

// DeleteContextResult says whether the context is gone.
type DeleteContextResult struct {
	Deleted bool
}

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

// errRetained: the context of a task that is still here is not removed.
var errRetained = failure.New(failure.Refused, "TASK_OPERATION_IN_PROGRESS")

func (s *Service) gone(id string) error {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if !s.opened || s.fenced {
		return ErrUnavailable
	}
	if _, held := s.state.Tab(id); held {
		return errRetained
	}
	return nil
}
