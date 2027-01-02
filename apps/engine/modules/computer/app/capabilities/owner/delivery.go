package owner

import (
	deliverycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

// Delivery composes recovery of saved outcomes over the mutation journal.
func (o *Capability) Delivery(store repoport.DeliveryStore) (*deliverycap.Capability, error) {
	o = o.own()
	id, _ := o.Held()
	return deliverycap.New(deliverycap.DeliveryDeps{
		Identity: delivery.IdentityOf(id),
		Gate:     o.locks(),
		Store:    store,
		Outcomes: o.Edits(),
		NewID:    o.newID,
	})
}
