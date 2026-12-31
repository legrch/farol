package connector

import (
	"context"
)

// ConfirmOwnerStop is for trusted root after the original endpoint close and
// withdrawal have both acknowledged. It cannot activate or republish this owner.
func (c *Capability) ConfirmOwnerStop(ctx context.Context) error {
	if c == nil || ctx == nil || ctx.Err() != nil {
		return failure()
	}
	c.gate.Lock()
	defer c.gate.Unlock()
	if ctx.Err() != nil || c.phase != withdrawn || !c.withdrawalConfirmed {
		return failure()
	}
	c.ownerStopConfirmed = true
	return nil
}
