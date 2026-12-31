package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (t *turn) recheck(ctx context.Context, binding task.Binding) error {
	err := t.authorized(ctx, binding)
	if err != nil {
		t.fence()
	}
	return err
}

// authorized is recheck without its fence.
func (t *turn) authorized(ctx context.Context, binding task.Binding) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return t.authority.Recheck(ctx, binding)
}

// permitted asks the authority of the binding for a mutation, before it is stored
// and after. A refusal fences the route, except for a control: its caller is
// another one each time, and one that is gone must not cost the running turn its
// control.
func (t *turn) permitted(ctx context.Context, action task.Action, binding task.Binding) error {
	if action == task.Message || action == task.Cancel {
		return t.authorized(ctx, binding)
	}
	return t.recheck(ctx, binding)
}

func (t *turn) fence() {
	if t.effects {
		t.route.Fence()
	}
}

// sendable asks the owned route once more after the last wait before an effect.
func (t *turn) sendable(action task.Action) error {
	err := t.route.Sendable(action)
	if err != nil {
		t.fence()
	}
	return err
}
