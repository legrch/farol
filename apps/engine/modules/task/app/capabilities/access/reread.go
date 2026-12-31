package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Reread asks a reading grant again after the read, and says why it refuses.
func (c *Capability) Reread(ctx context.Context, by capability.HandoffParty, reader *capability.HandoffGrant) error {
	if err := reader.RecheckJournal(ctx, reader.Selection.Binding()); err != nil {
		return err
	}
	if _, err := c.Covers(ctx, by, reader); err != nil {
		return err
	}
	if !c.d.Clock.Now().Before(reader.ExpiresAt) {
		return task.ErrUnavailable
	}
	return nil
}
