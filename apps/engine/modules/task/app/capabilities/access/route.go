package access

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Route is the saved route while it covers the stored binding. Else its Codex is
// found, and each read of the route grants the work anew.
func (c *Capability) Route(ctx context.Context, input capabilityport.RouteParams) (capabilityport.HandoffGrants, error) {
	saved, binding, begin := input.Saved, input.Binding, input.Begin

	if c.covering(ctx, saved, binding) != nil {
		return saved, nil
	}
	return c.found(ctx, binding, begin)
}

// covering is the one rule of when the saved route serves a stored binding: the
// grant it gives now, where that has control and is of exactly this binding. It
// leaves with the saved route.
func (c *Capability) covering(ctx context.Context, saved capabilityport.HandoffGrants, binding task.Binding) *capabilityport.HandoffGrant {
	if saved == nil {
		return nil
	}
	grant, err := c.Current(ctx, saved)
	if err != nil || !grant.Control || !grant.Selection.Binding().Same(binding) {
		return nil
	}
	return grant
}

// found is the route over the Codex that works on the binding.
func (c *Capability) found(ctx context.Context, binding task.Binding, begin bool) (capabilityport.HandoffGrants, error) {
	candidate, err := c.d.Work.Stored(ctx, capabilityport.StoredParams{
		Binding: binding,
		Begin:   begin,
	})
	if err != nil {
		return nil, err
	}
	return c.Chosen(candidate), nil
}
