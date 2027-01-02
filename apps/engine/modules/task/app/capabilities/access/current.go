package access

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Current reads the live grant of a route.
func (c *Capability) Current(ctx context.Context, route capabilityport.HandoffGrants) (*capabilityport.HandoffGrant, error) {
	grant, err := route.Current(ctx)
	if err != nil || !c.live(grant) {
		return nil, domain.ErrUnavailable
	}
	return grant, nil
}
