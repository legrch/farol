package handoff

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Enter counts a call in, unless the end of the handoff began. leave counts it
// out again.
func (c *Capability) Enter(effect bool) (leave func(), err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, domain.ErrUnavailable
	}
	c.used = true
	c.calls.add()
	if effect {
		c.changes.add()
	}
	return func() { c.leave(effect) }, nil
}

func (c *Capability) leave(effect bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if effect {
		c.changes.done()
	}
	c.calls.done()
}
