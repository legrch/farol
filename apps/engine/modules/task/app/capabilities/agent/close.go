package agent

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Close refuses every later call, ends the preparation and the reach under way
// and waits for them until ctx ends. Then what was begun may still run, which is domain.ErrUnknown;
// a later Close waits for the same ones again.
func (c *Capability) Close(ctx context.Context) error {
	if c.life == nil {
		return nil
	}
	c.mu.lock()
	c.end()
	under := []*flight{c.flight, c.reaching}
	c.mu.unlock()
	for _, shared := range under {
		if shared == nil {
			continue
		}
		select {
		case <-shared.done:
		case <-ctx.Done():
			select {
			case <-shared.done:
			default:
				return domain.ErrUnknown
			}
		}
	}
	return nil
}
