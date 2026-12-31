package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Retire takes no call any more, waits for the changes under way, ends the
// lifetime, which cuts the reads, and joins them, all within one budget. Of those
// changes only a stop still sends anything. A change or a call that outlasts its
// wait leaves the outcome unknown; the lifetime ends all the same, and its end
// fences what that call can still write. The handoff is ended once: every later
// Retire tells what the first did.
func (c *Capability) Retire(ctx context.Context) error {
	if c == nil {
		return nil
	}
	c.ending.do(func() { c.told = c.end(ctx) })
	return c.told
}

func (c *Capability) end(ctx context.Context) error {
	c.Settle(ctx)
	c.mu.lock()
	// Without the connector's operations only an owner's call opens a lifetime.
	// Where there was none, the end of the lifetime is not the handoff's to bring
	// on.
	used := c.rights.See || c.used
	calls := c.calls.drained()
	c.mu.unlock()
	if !used {
		return nil
	}
	// The end of the lifetime is not cut short by the wait for the changes.
	bounded, stop := c.within(context.WithoutCancel(ctx), c.clock.Now().Add(c.left))
	defer stop()
	var unfinished error
	if !c.settled {
		unfinished = task.ErrUnknown
	}
	return errors.Join(unfinished, c.retire(bounded, func(ctx context.Context) bool { return await(ctx, calls) }))
}
