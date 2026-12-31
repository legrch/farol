package owner

import (
	computerdelivery "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

// Delivery composes pending edit delivery over this sole mutation owner, which
// the runtime exposes instead of the raw edit methods. An edit is dispatched
// under publication. A nil owner and one without its root hold no clock, and
// are refused.
func (o *Capability) Delivery(store computerrepo.DeliveryStore, publication computercapability.FolderPublication) (*computerdelivery.Capability, error) {
	o = o.own()
	id, clock := o.Held()
	return computerdelivery.New(computerdelivery.DeliveryDependencies{
		Identity: deliverydomain.IdentityOf(id),
		Gate:     o.locks(),
		Store:    store, Outcomes: o.Edits(), Publication: publication, Clock: clock, NewID: o.newID})
}
