package connector

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// WithdrawOriginalStop consumes the existing connector participant exactly
// once under its original C7 parent. Ordinary connector withdrawal is not a
// fallback after C7 fences the current approval gate.
func (c *Capability) WithdrawOriginalStop(ctx context.Context, parentID string) error {
	if c == nil || parentID == "" {
		return failure()
	}
	c.gate.Lock()
	if c.phase == withdrawn || ctx == nil || ctx.Err() != nil {
		c.gate.Unlock()
		return failure()
	}
	c.phase = withdrawn
	id := c.binding.ParticipantID
	c.gate.Unlock()
	if err := c.journal.WithdrawConnectorForStop(ctx, capabilityport.WithdrawConnectorForStopParams{
		ParentID:      parentID,
		ParticipantID: id,
	}); err != nil {
		return classify(err)
	}
	c.gate.Lock()
	c.withdrawalConfirmed = c.publicationConfirmed && ctx.Err() == nil
	c.gate.Unlock()
	return nil
}
