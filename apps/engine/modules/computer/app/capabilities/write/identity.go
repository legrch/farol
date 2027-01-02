package write

import clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"

// Identity is the root identity as it is now.
func (c *Capability) Identity() clientport.ConnectorIdentity {
	return c.d.Identity.Identity()
}
