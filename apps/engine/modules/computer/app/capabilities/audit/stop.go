package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Stop writes the start of the core's stop, once. Its end is written by Stopped
// when the other owners closed; without it the start stays unanswered.
func (c *Capability) Stop(ctx context.Context) (recorded bool, err error) {
	if err := c.open(); err != nil {
		return false, err
	}
	if err := ready(ctx); err != nil {
		return false, err
	}
	c.Gate.Lock()
	defer c.Gate.Unlock()
	if c.stopping != nil {
		return false, nil
	}
	start := audit.Stopping(c.Repository.NewID(), c.Repository.NewID(), c.Clock.Now().UnixMilli())
	c.stopping = &start
	return c.appendOwn(start), nil
}
