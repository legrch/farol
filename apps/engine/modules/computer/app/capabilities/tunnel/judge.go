package tunnel

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Judge names who judges what the desktop asks, nil for nobody. Until then,
// and where there is none, a choice of a client and a health check are refused.
func (c *Capability) Judge(by capabilityport.TunnelJudge) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.judge = by
}
