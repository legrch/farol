package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Polling is the owner's read of its poll counters, nil without an owner.
func (c *Capability) Polling(ctx context.Context) *tunnel.Polling {
	owner := c.held()
	if owner == nil {
		return nil
	}
	return owner.Polling(ctx)
}
