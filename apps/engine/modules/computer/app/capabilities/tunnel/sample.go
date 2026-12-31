package tunnel

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Sample probes the running transport once and judges it as Check does. No sample
// is taken for a caller that stopped waiting: a probe it cut short says nothing
// about the runtime.
func (c *Capability) Sample(ctx context.Context, runtimeGeneration string) (connector.Verdict, bool) {
	if ctx.Err() != nil {
		return "", false
	}
	owner := c.held()
	ready := owner != nil && owner.Ready(ctx)
	if ctx.Err() != nil {
		return "", false
	}
	_, verdict := sampled(c.Snapshot(), runtimeGeneration, ready)
	return verdict, true
}
