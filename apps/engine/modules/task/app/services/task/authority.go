package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (s *Service) recheck(ctx context.Context, binding task.Binding) error {
	err := s.authorized(ctx, binding)
	if err != nil {
		s.fence()
	}
	return err
}

// authorized is recheck without its fence.
func (s *Service) authorized(ctx context.Context, binding task.Binding) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.authority.Recheck(ctx, binding)
}

// permitted asks the authority of the binding for a mutation, before it is stored
// and after. A refusal fences the route, except for a control: its caller is
// another one each time, and one that is gone must not cost the running turn its
// control.
func (s *Service) permitted(ctx context.Context, action task.Action, binding task.Binding) error {
	if action == task.Message || action == task.Cancel {
		return s.authorized(ctx, binding)
	}
	return s.recheck(ctx, binding)
}

func (s *Service) fence() {
	if s.owned != nil {
		s.owned.Fence()
	}
}

// sendable asks the owned route once more after the last wait before an effect.
func (s *Service) sendable(action task.Action) error {
	if s.owned == nil {
		return nil
	}
	err := s.owned.Sendable(action)
	if err != nil {
		s.fence()
	}
	return err
}

// withheld answers a caller that lost authority after its operation, or the same
// one of a competing caller, was admitted. The effect happened or may have, so
// calling it refused would be false: the caller gets the unknown answer. Only a
// provider refusal is known to have changed nothing.
func withheld[T any](unknown *T, receipt task.Receipt, err error) (*T, error) {
	if receipt.State == task.Rejected {
		return nil, err
	}
	return unknown, nil
}
