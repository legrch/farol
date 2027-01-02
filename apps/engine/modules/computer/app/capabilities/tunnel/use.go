package tunnel

import (
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Use answers the owner of this host, and builds it for the first one. It is
// the owner the desktop's calls reach, so a backend never has two tunnels.
func (c *Capability) Use(host tunnel.Host) (clientport.Tunnel, string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.shut {
		return nil, tunnel.CodeWithdrawn
	}
	if c.owner == nil {
		owner, err := c.deps.Build(host, c.report)
		if err != nil {
			return nil, tunnel.CodeUnusable
		}
		c.owner, c.host = owner, host
	}
	if c.host != host {
		return nil, tunnel.CodeUnusable
	}
	return c.owner, ""
}
