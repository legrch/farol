package profile

import "context"

// TryHold is Hold without the wait: nil while another call is inside.
func (c *Capability) TryHold(ctx context.Context) (release func()) {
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
