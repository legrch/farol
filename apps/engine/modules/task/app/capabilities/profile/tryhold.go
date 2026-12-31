package profile

import (
	"context"
)

func (c *Capability) TryHold(ctx context.Context) func() {
	if c.available(ctx) != nil {
		return nil
	}
	select {
	case c.turnstile <- struct{}{}:
		return func() { <-c.turnstile }
	default:
		return nil
	}
}
