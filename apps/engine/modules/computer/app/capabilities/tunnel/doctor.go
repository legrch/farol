package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Doctor checks the written profile.
func (c *Capability) Doctor(ctx context.Context, doctor client.TunnelDoctor) error {
	owner, err := c.named()
	if err != nil {
		return err
	}
	return owner.Doctor(ctx, doctor)
}
