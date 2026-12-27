package binding

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (c *Capability) Recheck(ctx context.Context, b task.Binding) error {
	if b != c.selected {
		return task.ErrIdentity
	}
	return c.delegate.Recheck(ctx, b)
}
