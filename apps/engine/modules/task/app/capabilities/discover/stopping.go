package discover

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Stopping is Select for the stop of a running turn: the same search, for an
// executable that proves what a stop needs, not all that an unattended start does.
func (c *Capability) Stopping(ctx context.Context, saved codex.Expected) (codex.Probed, error) {
	return c.choose(ctx, saved, codex.Probed.Stoppable)
}
