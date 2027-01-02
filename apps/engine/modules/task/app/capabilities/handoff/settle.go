package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
)

// Settle takes no call any more and waits for the changes under way, which is
// the first part of Retire and of its budget. The run asks for it alone where it
// then withdraws the publication: what a change came to is recorded under that.
func (c *Capability) Settle(ctx context.Context) {
	if c == nil {
		return
	}
	c.settling.do(func() {
		c.mu.Lock()
		c.closed = true
		if c.stopReading != nil {
			c.stopReading()
		}
		changes := c.changes.drained()
		c.mu.Unlock()
		began := c.clock.Now()
		wait, cancel := c.deadlines.WithDeadline(ctx, began.Add(c.patience))
		defer cancel()
		c.settled = gate.Wait(wait, changes)
		c.left = c.total - c.clock.Now().Sub(began)
	})
}
