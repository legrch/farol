package root

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// WithSnapshot reads one participant from the journal.
func (c *Capability[M]) WithSnapshot(ctx context.Context, participantID string, inspect func(authority.Snapshot) error) error {
	return c.d.Journal().WithSnapshot(ctx, participantID, inspect)
}
