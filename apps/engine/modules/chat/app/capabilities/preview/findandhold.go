package preview

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// FindAndHold reserves the preview for one command and names it. A second command is
// refused instead of kept waiting: it may arrive on the one reader that the first
// one's page answers need.
func (c *Capability) FindAndHold() (*capabilityport.Preview, error) {
	c.gate.Lock()
	defer c.gate.Unlock()
	if c.busy {
		return nil, domain.ErrPreviewBusy
	}
	c.busy = true
	return c.held, nil
}
