package tunnel

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Use answers the owner of this host, and builds it for the first one. It is
// the owner the desktop's calls reach, so a backend never has two tunnels.
func (c *Capability) Use(host tunnel.Host) *capabilityport.UseResult {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.shut {
		return &capabilityport.UseResult{
			Code: tunnel.CodeWithdrawn,
		}
	}
	if c.owner == nil {
		owner, err := c.deps.Factory.Build(clientport.BuildParams{
			Host:     host,
			Observer: c.report,
		})
		if err != nil {
			return &capabilityport.UseResult{
				Code: tunnel.CodeUnusable,
			}
		}
		c.owner, c.host = owner, host
	}
	if c.host != host {
		return &capabilityport.UseResult{
			Code: tunnel.CodeUnusable,
		}
	}
	return &capabilityport.UseResult{
		Tunnel: c.owner,
	}
}
