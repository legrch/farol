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
// and after. A refusal fences the route, except for a control of a task without a
// parent: its caller is another one each time, and one that is gone must not cost
// the running turn its control.
func (s *Service) permitted(ctx context.Context, action task.Action, binding task.Binding, parent task.Parent) error {
	if parent == (task.Parent{}) && (action == task.Message || action == task.Cancel) {
		return s.authorized(ctx, binding)
	}
	return s.recheck(ctx, binding)
}

// admissible asks both authorities before an intent is stored. The write boundary
// asks again.
func (s *Service) admissible(ctx context.Context, action task.Action, binding task.Binding, parent task.Parent) error {
	if err := s.permitted(ctx, action, binding, parent); err != nil {
		return err
	}
	return s.recheckParent(ctx, parent)
}

// recheckParent is a negative fence for new effects and mutation acknowledgements,
// not a prerequisite for ordinary historical reads. Parentless Tasks keep their
// existing behavior. Binding and parent checks remain independent authorities.
func (s *Service) recheckParent(ctx context.Context, parent task.Parent) error {
	if err := ctx.Err(); err != nil {
		s.fence()
		return err
	}
	if !parent.Valid() {
		s.fence()
		return task.ErrIdentity
	}
	if parent == (task.Parent{}) {
		return nil
	}
	err := s.authority.RecheckParent(ctx, parent)
	if err != nil {
		s.fence()
	}
	return err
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
