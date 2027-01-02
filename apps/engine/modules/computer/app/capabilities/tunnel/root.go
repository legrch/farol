package tunnel

import capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"

// Root names the client's folder, false until the desktop named the host.
func (c *Capability) Root() *capabilityport.RootResult {
	host, known := c.hosted()
	return &capabilityport.RootResult{
		Directory: host.Root,
		Known:     known,
	}
}
