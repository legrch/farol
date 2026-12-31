package root

import "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"

// SlotPort is slot as the connector operations use it. A root that was not
// composed gives a slot without a root, which is never ready.
func (c *Capability[M]) SlotPort(slot *session.Slot[*Parts[M]]) session.SlotPort[*Parts[M]] {
	var home *session.SlotHome[*Parts[M]]
	if c != nil {
		home = c.home
	}
	return session.PortOf(slot, home)
}
