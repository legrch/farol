package audit

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Flush stores what is left of a writer. Every append is on disk when it is
// answered, so there is nothing else to wait for than the gate.
func (c *Capability) Flush(ctx context.Context, params capabilityport.FlushParams) (saved bool, err error) {
	if err := c.open(); err != nil {
		return false, err
	}
	if err := ready(ctx); err != nil {
		return false, err
	}
	c.Gate.Lock()
	defer c.Gate.Unlock()
	// Both are tried: the writer's counts and the log's own, which may be owed.
	kept := c.keep(params.Writer, params.Counters)
	published := c.publish()
	return kept && published, nil
}
