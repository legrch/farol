package delivery

import (
	"context"
)

type FreezeForRetirementCommand struct{}
type FreezeForRetirementResult struct{}

// FreezeForRetirement refuses every later call, then judges the lifetime. The
// freeze is permanent even when initialization fails. A nil Capability was never
// composed and owes nothing.
func (d *Capability) FreezeForRetirement(ctx context.Context, _ FreezeForRetirementCommand) (*FreezeForRetirementResult, error) {
	if d == nil {
		return &FreezeForRetirementResult{}, nil
	}
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	d.frozen = true
	if err := d.initialize(ctx); err != nil {
		return nil, err
	}
	if err := d.owner.freeze(ctx); err != nil {
		return nil, err
	}
	return &FreezeForRetirementResult{}, nil
}
