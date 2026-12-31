package host

import rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"

// Admissions is what a folder command asks of the desktop before the connector
// reservation. Each asking samples the facts first and then busy, which says
// whether the connector's slot is taken.
func (c *Capability) Admissions(busy func() bool) func() rules.Facts {
	return func() rules.Facts {
		held := c.Facts()
		return rules.Facts{Closed: held.Closed, Connecting: busy()}
	}
}
