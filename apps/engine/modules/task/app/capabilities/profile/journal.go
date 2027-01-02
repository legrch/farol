package profile

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

// Journal is the one journal of the lifetime.
func (c *Capability) Journal() capabilityport.ProfileJournal { return c.d.Journal }
