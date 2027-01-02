package audit

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Retained reads the log once for a reader that names the workspaces itself:
// its settled entries, what nobody could record and whether the read lost
// anything, without the stored counts of writer, whose owner holds newer ones.
// It keeps no page and never prunes.
func (c *Capability) Retained(ctx context.Context, params capabilityport.RetainedParams) (audit.Read, error) {
	if err := c.open(); err != nil {
		return audit.Read{}, err
	}
	if err := ready(ctx); err != nil {
		return audit.Read{}, err
	}
	c.Gate.Lock()
	defer c.Gate.Unlock()
	return c.read(params.Labels, params.Writer), nil
}
