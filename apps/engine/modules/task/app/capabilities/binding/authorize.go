package binding

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (a *Capability) Recheck(ctx context.Context, b task.Binding) error {
	if b != a.selected {
		return task.ErrIdentity
	}
	return a.delegate.Recheck(ctx, b)
}

func (a *Capability) RecheckParent(ctx context.Context, p task.Parent) error {
	return a.delegate.RecheckParent(ctx, p)
}
