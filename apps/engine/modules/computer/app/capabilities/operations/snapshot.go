package operations

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Snapshot is that of the log. The work of a call that only reads ends with its
// answer.
func (c *Capability) Snapshot(ctx context.Context, writer, known, cursor string) (*audit.Page, error) {
	return reading(ctx, c.calls, func(ctx context.Context) (*audit.Page, error) { return c.Log.Snapshot(ctx, writer, known, cursor) })
}
