package dispatch

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// OpenLocal joins the launch that the local client may use now.
func (c *Capability) OpenLocal(ctx context.Context) (*Session, error) {
	if c.dependencies.Local == nil {
		return nil, client.ErrNoLaunch
	}
	launch, err := c.dependencies.Local.Current(ctx)
	if err != nil {
		return nil, client.ErrNoLaunch
	}
	return c.open(ctx, launch)
}
