package tunnel

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Listen names who takes the reports of the owner that is built later.
func (c *Capability) Listen(report func(tunnel.Report)) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if report == nil {
		c.report = nil
		return
	}
	c.report = listener(report)
}
