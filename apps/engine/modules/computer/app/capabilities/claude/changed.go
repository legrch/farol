package claude

import capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"

var _ capabilityport.ClaudeChanges = (*Capability)(nil)

// Changed is taken before the document is read so a writer cannot slip between
// reading the grant and subscribing to its successor.
func (c *Capability) Changed() <-chan struct{} {
	c.gate.Lock()
	defer c.gate.Unlock()
	if c.changed == nil {
		c.changed = make(chan struct{})
	}
	return c.changed
}

func (c *Capability) signal() {
	c.gate.Lock()
	defer c.gate.Unlock()
	if c.changed != nil {
		close(c.changed)
		c.changed = nil
	}
}
