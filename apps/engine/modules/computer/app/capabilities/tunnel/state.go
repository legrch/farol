package tunnel

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// State is the owner's observation, from memory: zero before one is built.
func (c *Capability) State() tunnel.State {
	owner := c.held()
	if owner == nil {
		return tunnel.State{}
	}
	return owner.State()
}
