package delivery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// Observe offers the outcome of a saved pending edit and sends nothing.
func (d *Capability) Observe(ctx context.Context, held rules.Pending) (*capability.FolderOffer, error) {
	if err := d.open(ctx); err != nil {
		return nil, err
	}
	offer, err := d.reoffer(ctx, saved(held))
	if err != nil {
		return nil, proven(ctx, err)
	}
	return offer, nil
}

// reoffer is the part of Observe under Gate. Offering an uncertainty can durably
// invalidate verification, so it is an effect.
func (d *Capability) reoffer(ctx context.Context, pending delivery.Pending) (*capability.FolderOffer, error) {
	d.dependencies.Gate.Lock()
	defer d.dependencies.Gate.Unlock()
	if d.frozen {
		return nil, errEffectUnsettled
	}
	if err := d.initialize(ctx); err != nil {
		return nil, err
	}
	return d.offer(ctx, pending)
}
