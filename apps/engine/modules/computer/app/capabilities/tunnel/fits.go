package tunnel

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Fits is the code that refuses host, empty for the host of the owner there is and
// for any host before there is one. It builds nothing.
func (c *Capability) Fits(host tunnel.Host) string {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	switch {
	case c.shut:
		return tunnel.CodeWithdrawn
	case c.owner != nil && c.host != host:
		return tunnel.CodeUnusable
	}
	return ""
}
