package execution

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Select takes the one lease of an ordinary operation that expects a binding.
func (c *Capability) Select(ctx context.Context, params capabilityport.ReadRouteSelectParams) (capabilityport.ExecutionAccessRepository, error) {
	expected := params.Expected
	kind := params.Kind

	if c == nil || c.Clock == nil {
		return nil, unavailable()
	}
	// Exactly one immutable ordinary read lease for this entire parsed operation.
	// Computer's snapshot gate encloses the existing Chat no-IO owner gate.
	lease, err := c.admitJoined(ctx, kind)
	return expect(lease, err, expected)
}
