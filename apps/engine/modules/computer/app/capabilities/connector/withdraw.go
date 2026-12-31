package connector

import (
	"context"
)

// Withdraw makes liveness negative FIRST, then publishes revocation outside the
// gate. It attempts persistence once even if admission is still pending. A late
// admission commit cannot reopen this owner; root must reconcile its retained
// journal separately without replaying Publish or this withdrawal.
func (c *Capability) Withdraw(ctx context.Context) error {
	if c == nil {
		return failure()
	}
	c.gate.Lock()
	if c.phase == withdrawn {
		c.gate.Unlock()
		return failure()
	}
	c.phase = withdrawn
	id := c.binding.ParticipantID
	c.gate.Unlock()
	if err := c.journal.WithdrawConnector(ctx, id); err != nil {
		return classify(err)
	}
	c.gate.Lock()
	c.withdrawalConfirmed = c.publicationConfirmed && ctx != nil && ctx.Err() == nil
	c.gate.Unlock()
	return nil
}
