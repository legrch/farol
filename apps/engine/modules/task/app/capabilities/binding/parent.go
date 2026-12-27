package binding

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// RecheckParent leaves the parent to the delegate: the selection names no parent.
func (c *Capability) RecheckParent(ctx context.Context, p task.Parent) error {
	return c.delegate.RecheckParent(ctx, p)
}
