package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Stopped writes the end of a stop that Stop began, once; confirmed is that
// every other owner closed. recorded says that the end is on disk.
func (c *Capability) Stopped(ctx context.Context, confirmed bool) (recorded bool, err error) {
	if err := c.open(); err != nil {
		return false, err
	}
	if err := ready(ctx); err != nil {
		return false, err
	}
	c.Gate.Lock()
	defer c.Gate.Unlock()
	if c.stopping == nil || c.stopped {
		return false, nil
	}
	c.stopped = true
	return c.appendOwn(audit.Stopped(*c.stopping, c.Repository.NewID(), c.Clock.Now().UnixMilli(), confirmed)), nil
}
