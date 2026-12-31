package access

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Current reads the live grant of a route.
func (c *Capability) Current(ctx context.Context, route capability.HandoffGrants) (*capability.HandoffGrant, error) {
	grant, err := route.Current(ctx)
	if err != nil || !c.live(grant) {
		return nil, task.ErrUnavailable
	}
	return grant, nil
}
