package tunnel

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Judged is who judges what the desktop asks, nil for nobody.
func (c *Capability) Judged() capability.TunnelJudge {
	c.mutex.lock()
	defer c.mutex.unlock()
	return c.judge
}
