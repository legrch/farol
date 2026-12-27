package binding

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (c *Capability) Resolve(ctx context.Context, q task.Selection) (task.Binding, error) {
	b, err := c.delegate.Resolve(ctx, q)
	if err != nil {
		return task.Binding{}, err
	}
	if b != c.selected {
		return task.Binding{}, task.ErrIdentity
	}
	return b, nil
}
