package connector

import (
	"context"
)

// Release ends this owner's liveness FIRST and keeps its known participant
// live in the journal for a later owner of the same connector generation, which
// must Resume it through its own host guard. It writes nothing. Without a known
// publication or resume readback it refuses, and the caller must Withdraw.
func (c *Capability) Release(ctx context.Context) error {
	if c == nil || ctx == nil {
		return failure()
	}
	c.gate.Lock()
	defer c.gate.Unlock()
	if c.phase == withdrawn || !c.publicationConfirmed || ctx.Err() != nil {
		return failure()
	}
	c.phase = withdrawn
	return nil
}
