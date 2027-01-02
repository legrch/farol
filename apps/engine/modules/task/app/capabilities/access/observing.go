package access

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Observing is the grant over which Codex may be asked about the binding of a
// row. begin lets a Codex be started for it.
func (c *Capability) Observing(ctx context.Context, route capabilityport.HandoffGrants, binding task.Binding, begin bool) (*capabilityport.HandoffGrant, error) {
	// The saved route goes first while it lasts.
	if grant := c.covering(ctx, route, binding); grant != nil {
		return grant, nil
	}
	agents, err := c.found(ctx, binding, begin)
	if err != nil {
		return nil, err
	}
	grant, err := agents.Current(ctx)
	if err != nil {
		return nil, err
	}
	if !c.live(grant) || !grant.Control {
		return nil, domain.ErrUnavailable
	}
	if !grant.Selection.Binding().Same(binding) {
		return nil, domain.ErrIdentity
	}
	return grant, nil
}
