package profile

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
)

// Journal is the one journal of the lifetime.
func (c *Capability) Journal() repo.ProfileJournal { return c.d.Journal }
