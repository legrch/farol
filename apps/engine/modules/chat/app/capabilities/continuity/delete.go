package continuity

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	requestInvalid failureCode = "HOST_COMPACTION_REQUEST_INVALID"
	// nameLimit bounds the name of a task that the records can hold.
	nameLimit = 160
)

// Delete removes the context of a task that is gone, whether or not the recovery
// read the store, and then releases its fences: a task that is gone has no owner
// left to observe its summaries. Before the recovery concluded, its fences wait
// for that.
func (c *Capability) Delete(ctx context.Context, task string) error {
	if c == nil {
		return errNoStore
	}
	end, err := c.take(ctx)
	if err != nil {
		return err
	}
	defer end()
	if _, ok := session.Text(task, nameLimit); !ok {
		return requestInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	binding := session.StoredBinding(task)
	c.closed(ctx, binding)
	if err := ctx.Err(); err != nil {
		return err
	}
	// Once begun it is finished: one that stops part way leaves a lease.
	if err := c.deps.Tasks.DeleteTask(context.WithoutCancel(ctx), binding); err != nil {
		return err
	}
	c.release(ctx, task)
	return nil
}
