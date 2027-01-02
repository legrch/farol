package root

import (
	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// SlotPort is slot as the connector operations use it. A root that was not
// composed gives a slot without a root, which is never ready.
func (c *Capability[M]) SlotPort(slot *sessioncap.Slot[*Parts[M]]) sessioncap.SlotPort[*Parts[M]] {
	var home capabilityport.SlotHome[*Parts[M]]
	if c != nil {
		home = c.home
	}
	return sessioncap.PortOf(slot, home)
}
