package root

import (
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Guard builds the slot's host guard; the slot's parts hold it from here on.
func (c *Capability[M]) Guard(params capabilityport.GuardParams) *capabilityport.GuardResult[*Parts[M]] {
	host := params.Host
	bound := params.Publication
	fence := params.Fence

	guard := publicationcap.NewGuard(c.d.Publications, c.d.Gate.NewGuard(), c.d.Lifetime, host, bound, fence)
	return &capabilityport.GuardResult[*Parts[M]]{
		Attachment: &Parts[M]{Guard: guard},
		Revocation: guard,
	}
}
