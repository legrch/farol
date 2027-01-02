package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Sample probes the running transport once and judges it as Check does. No sample
// is taken for a caller that stopped waiting: a probe it cut short says nothing
// about the runtime.
func (c *Capability) Sample(ctx context.Context, runtimeGeneration string) *connector.Verdict {
	if ctx.Err() != nil {
		return nil
	}
	owner := c.held()
	ready := owner != nil && owner.Ready(ctx)
	if ctx.Err() != nil {
		return nil
	}
	_, verdict := sampled(c.Snapshot(), runtimeGeneration, ready)
	sample := connector.Verdict(verdict)
	return &sample
}
