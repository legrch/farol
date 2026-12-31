package drain

import "context"

// Session is the retirement sequence for a fresh session, which publishes no
// receipt of its retirement.
func (c *Capability) Session(ctx context.Context) error {
	_, err := c.Retire(ctx)
	return err
}
