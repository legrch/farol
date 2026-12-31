package turn

import "context"

// Acknowledge says that the result of a retained turn was delivered.
func (c *Capability) Acknowledge(ctx context.Context, handle, resultID string) error {
	held, err := c.find(handle)
	if err != nil {
		return err
	}
	return held.live.AcknowledgeResult(ctx, held.binding, resultID)
}
