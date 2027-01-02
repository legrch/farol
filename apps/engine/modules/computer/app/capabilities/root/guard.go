package root

import (
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Guard builds the slot's host guard; the slot's parts hold it from here on.
func (c *Capability[M]) Guard(host connector.Host, bound identity.Publication, fence uint64) (*Parts[M], capabilityport.ConnectorRevocation) {
	guard := publicationcap.NewGuard(c.d.Publications, c.d.Gate(), c.d.Lifetime, host, bound, fence)
	return &Parts[M]{Guard: guard}, guard
}
