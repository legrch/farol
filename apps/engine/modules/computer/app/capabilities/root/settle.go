package root

import (
	"context"
)

// Settle is Shutdown under the caller's bound. The log closes first. A root
// that was not composed has no session to end.
func (c *Capability[M]) Settle(ctx context.Context, closeLog func()) error {
	closeLog()
	if c == nil {
		return nil
	}
	sessions := c.d.Sessions.Sessions()
	if sessions == nil {
		return nil
	}
	return sessions.Shutdown(ctx)
}
