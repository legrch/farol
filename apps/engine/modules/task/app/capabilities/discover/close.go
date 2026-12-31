package discover

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Close begins no read any more, cancels those under way, given up or waited
// for, and waits for them until ctx ends. Then one may still run, which is
// task.ErrUnknown; a later Close waits for it again.
func (c *Capability) Close(ctx context.Context) error {
	c.mu.lock()
	c.closed = true
	var running []*begun
	for r := range c.reads {
		r.cancel()
		running = append(running, r)
	}
	c.mu.unlock()
	for _, r := range running {
		select {
		case <-r.over:
		case <-ctx.Done():
			if !r.done() {
				return task.ErrUnknown
			}
		}
	}
	return nil
}
