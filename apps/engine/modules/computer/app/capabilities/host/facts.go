package host

import "github.com/legrch/farol/apps/engine/modules/computer/domain/host"

// Facts answers from memory.
func (c *Capability) Facts() host.Facts {
	c.mu.lock()
	defer c.mu.unlock()
	if !c.pushed {
		return host.Careful()
	}
	result := host.Facts{
		Closed: c.closed(), Configuring: c.held.Configuring,
		Fresh: c.held.Fresh, Told: c.held.Resources.Clone(),
	}
	for _, kind := range c.entries {
		if kind == host.Edit {
			result.Editing = true
		} else {
			result.Task = true
		}
	}
	return result
}
