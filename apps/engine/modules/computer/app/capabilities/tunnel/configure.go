package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Configure writes the client's profile.
func (c *Capability) Configure(ctx context.Context, configuration client.TunnelConfiguration) error {
	owner, err := c.named()
	if err != nil {
		return err
	}
	return owner.Configure(ctx, configuration)
}
