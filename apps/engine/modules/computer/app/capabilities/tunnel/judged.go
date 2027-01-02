package tunnel

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Judged is who judges what the desktop asks, nil for nobody.
func (c *Capability) Judged() capabilityport.TunnelJudge {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.judge
}
