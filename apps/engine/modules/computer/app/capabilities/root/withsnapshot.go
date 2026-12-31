package root

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
)

// WithSnapshot reads one participant from the journal.
func (c *Capability[M]) WithSnapshot(ctx context.Context, participantID string, inspect func(port.AccessSnapshot) error) error {
	return c.d.Journal().WithSnapshot(ctx, participantID, inspect)
}
