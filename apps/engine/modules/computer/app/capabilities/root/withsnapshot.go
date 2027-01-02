package root

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// WithSnapshot reads one participant from the journal.
func (c *Capability[M]) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	return c.d.Journal.ConnectorJournal().WithSnapshot(ctx, params)
}
