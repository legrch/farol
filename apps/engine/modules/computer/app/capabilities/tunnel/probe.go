package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Probe asks a file for its version and command surface.
func (c *Capability) Probe(ctx context.Context, selection tunnel.Selection) (*tunnel.Probed, error) {
	owner, err := c.named()
	if err != nil {
		return nil, err
	}
	return owner.Probe(ctx, selection)
}
