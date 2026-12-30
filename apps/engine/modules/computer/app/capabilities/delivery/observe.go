package delivery

import (
	"context"
)

type ObserveCommand struct{ Pending Pending }
type ObserveResult struct{ Offer Offer }

// Observe offers the outcome of a retained pending without dispatching. Offering
// an uncertainty can durably invalidate verification, so it is an effect.
func (d *Capability) Observe(ctx context.Context, cmd ObserveCommand) (*ObserveResult, error) {
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	if d.frozen {
		return nil, errEffectUnsettled
	}
	if err := d.initialize(ctx); err != nil {
		return nil, err
	}
	offer, err := d.offer(ctx, cmd.Pending)
	if err != nil {
		return nil, err
	}
	return &ObserveResult{Offer: offer}, nil
}
