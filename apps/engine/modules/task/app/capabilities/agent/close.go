package agent

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Close refuses every later call, ends the preparation under way and waits for
// it until ctx ends. Then what was begun may still run, which is task.ErrUnknown;
// a later Close waits for the same preparation again.
func (c *Capability) Close(ctx context.Context) error {
	c.mu.lock()
	c.end()
	shared := c.flight
	c.mu.unlock()
	if shared != nil {
		select {
		case <-shared.done:
		case <-ctx.Done():
			select {
			case <-shared.done:
			default:
				return task.ErrUnknown
			}
		}
	}
	return nil
}
