package preview

import capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"

// Release ends the command and keeps the preview it leaves, nil for none.
func (c *Capability) Release(held *capabilityport.Preview) {
	c.gate.Lock()
	defer c.gate.Unlock()
	c.held, c.busy = held, false
}
