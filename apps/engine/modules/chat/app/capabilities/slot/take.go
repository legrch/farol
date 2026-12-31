package slot

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	rules "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
)

// Take reserves the slot for one command and names the held preview. A
// second command is refused instead of kept waiting: it may arrive on the one
// reader that the first one's page answers need.
func (c *Capability) Take() (*capability.Preview, error) {
	c.gate.Lock()
	defer c.gate.Unlock()
	if c.busy {
		return nil, rules.ErrBusy
	}
	c.busy = true
	return c.held, nil
}
