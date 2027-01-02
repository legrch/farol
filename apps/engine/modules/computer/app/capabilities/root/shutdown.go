package root

import (
	"context"
	"time"
)

// Shutdown settles the slot within five seconds and ends the lifetime.
func (c *Capability[M]) Shutdown(closeLog func()) error {
	if c == nil {
		return c.Settle(context.Background(), closeLog)
	}
	ctx, cancel := c.d.Deadlines.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Settle(ctx, closeLog)
}
