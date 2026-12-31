package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Health is the owner's health read, nil without an owner.
func (c *Capability) Health(ctx context.Context) *tunnel.Health {
	owner := c.held()
	if owner == nil {
		return nil
	}
	return owner.Health(ctx)
}
