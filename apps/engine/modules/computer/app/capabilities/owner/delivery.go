package owner

import (
	deliverycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

// Delivery composes pending edit delivery over this sole mutation owner, which
// the runtime exposes instead of the raw edit methods. An edit is dispatched
// under publication. A nil owner and one without its root hold no clock, and
// are refused.
func (o *Capability) Delivery(store repo.DeliveryStore, publication capability.FolderPublication) (*deliverycap.Capability, error) {
	o = o.own()
	id, clock := o.Held()
	return deliverycap.New(deliverycap.DeliveryDependencies{
		Identity: delivery.IdentityOf(id),
		Gate:     o.locks(),
		Store:    store, Outcomes: o.Edits(), Publication: publication, Clock: clock, NewID: o.newID})
}
