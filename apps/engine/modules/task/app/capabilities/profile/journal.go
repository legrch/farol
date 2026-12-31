package profile

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

// Journal is the one journal of the lifetime.
func (c *Capability) Journal() capability.ProfileJournal { return c.d.Journal }
