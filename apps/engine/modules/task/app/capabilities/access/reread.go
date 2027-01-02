package access

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Reread asks a reading grant again after the read, and says why it refuses.
func (c *Capability) Reread(ctx context.Context, input capabilityport.RereadParams) error {
	by, reader := input.Party, input.Reader

	if err := reader.RecheckJournal(ctx, reader.Selection.Binding()); err != nil {
		return err
	}
	if _, err := c.Covers(ctx, capabilityport.CoversParams{
		Party: by,
		Grant: reader,
	}); err != nil {
		return err
	}
	if !c.d.Clock.Now().Before(reader.ExpiresAt) {
		return domain.ErrUnavailable
	}
	return nil
}
