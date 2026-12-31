package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Start starts the client once.
func (c *Capability) Start(ctx context.Context, start client.TunnelStart) (*client.TunnelStarted, error) {
	owner, err := c.named()
	if err != nil {
		return nil, err
	}
	return owner.Start(ctx, start)
}
