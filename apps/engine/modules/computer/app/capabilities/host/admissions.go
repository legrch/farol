package host

import "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"

// Admissions is what a folder command asks of the desktop before the connector
// reservation. Each asking samples the facts first and then busy, which says
// whether the connector's slot is taken.
func (c *Capability) Admissions(busy func() bool) func() folder.Facts {
	return func() folder.Facts {
		held := c.Facts()
		return folder.Facts{
			Closed:     held.Closed,
			Connecting: busy(),
		}
	}
}
