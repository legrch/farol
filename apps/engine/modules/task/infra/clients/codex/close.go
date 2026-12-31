package codex

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Close fences both an in-flight Launch and the retained original proxy. It
// never interrupts a provider turn or repeats termination/exit collection. Its
// bounded wait runs outside the read gate, including from authority callbacks.
func (c *Client) Close(ctx context.Context) error {
	if ctx == nil {
		return domain.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, closeBudget)
	defer cancel()
	c.mu.Lock()
	if !c.closeStarted {
		c.closed.Store(true)
		c.closeStarted = true
		// Cleanup stays owned when a caller is cancelled, including by closing
		// this same Client lifetime from its own authority callback. Detach its
		// cancellation, but retain the first owner's already capped deadline.
		deadline, _ := ctx.Deadline()
		c.closeCtx, c.closeCancel = context.WithDeadline(context.Background(), deadline)
		// Retain an expired first owner's uncertainty before fast cleanup can
		// publish a late exit proof. An inert client has no original to join.
		if c.attempted && ctx.Err() != nil {
			c.closeErr = domain.ErrUnknown
		}
	}
	c.mu.Unlock()
	c.cancel()
	c.scheduleCleanup()
	// Completed cleanup wins over a later caller cancellation.
	select {
	case <-c.closeDone:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.closeErr
	default:
	}
	c.mu.Lock()
	retained := c.closeErr
	c.mu.Unlock()
	if retained != nil {
		return retained
	}
	select {
	case <-c.closeDone:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.closeErr
	case <-ctx.Done():
		c.mu.Lock()
		defer c.mu.Unlock()
		select {
		case <-c.closeDone:
			return c.closeErr
		default:
			c.closeErr = domain.ErrUnknown
			return c.closeErr
		}
	}
}
