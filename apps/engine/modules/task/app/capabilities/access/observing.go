package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Observing is the grant over which Codex may be asked about the binding of a
// row. begin lets a Codex be started for it.
func (c *Capability) Observing(ctx context.Context, route capability.HandoffGrants, binding task.Binding, begin bool) (*capability.HandoffGrant, error) {
	// The saved route goes first while it lasts, and leaves with it.
	if grant, err := c.Current(ctx, route); err == nil && grant.Control && grant.Selection.Binding().Same(binding) {
		return grant, nil
	}
	candidate, err := c.d.Work.Stored(ctx, binding, begin)
	if err != nil {
		return nil, err
	}
	grant, err := c.d.Agents.Execute(ctx, candidate)
	if err != nil {
		return nil, err
	}
	if !c.live(grant) || !grant.Control {
		return nil, task.ErrUnavailable
	}
	if !grant.Selection.Binding().Same(binding) {
		return nil, task.ErrIdentity
	}
	return grant, nil
}
