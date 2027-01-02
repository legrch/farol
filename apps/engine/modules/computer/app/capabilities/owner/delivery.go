package owner

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	deliverycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

// Delivery composes recovery of saved outcomes over the mutation journal.
func (o *Capability) Delivery(store repoport.Deliveries) (*deliverycap.Capability, error) {
	o = o.own()
	id, _ := o.Held()
	var lock gate.Gate
	if o.locks != nil {
		lock = o.locks.NewGate()
	}
	return deliverycap.New(deliverycap.DeliveryDeps{
		Identity: delivery.IdentityOf(id),
		Gate:     lock,
		Store:    store,
		Outcomes: o.Edits(),
		IDs:      o.ids,
	})
}
