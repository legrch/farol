package binding

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (a *Capability) Resolve(ctx context.Context, q task.Selection) (task.Binding, error) {
	b, err := a.delegate.Resolve(ctx, q)
	if err != nil {
		return task.Binding{}, err
	}
	if b != a.selected {
		return task.Binding{}, task.ErrIdentity
	}
	return b, nil
}
