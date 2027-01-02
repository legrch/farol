package prepared

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// Recover leaves the copies of a task that is already held or being copied. One that cannot be
// done ends the taking in of files for this run.
func (c *Capability) Recover(ctx context.Context) error {
	unlock, err := c.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if c.held != nil || c.pending != nil {
		return ErrUnavailable
	}
	if err := c.parts.Files.SweepFiles(ctx); err != nil {
		c.broken = true
		return domain.ErrAttachmentStaging
	}
	return nil
}
