package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (c *Capability) Hold(ctx context.Context) (func(), error) {
	if err := c.available(ctx); err != nil {
		return nil, err
	}
	select {
	case c.turnstile <- struct{}{}:
	case <-ctx.Done():
		return nil, task.ErrUnavailable
	}
	// The wait may have outlived the lifetime.
	if err := c.available(ctx); err != nil {
		<-c.turnstile
		return nil, err
	}
	return func() { <-c.turnstile }, nil
}
