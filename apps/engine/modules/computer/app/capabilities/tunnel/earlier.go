package tunnel

// Earlier checks the client folder even before the desktop names its host.
func (c *Capability) Earlier() bool {
	host, _ := c.hosted()
	return c.deps.Factory.Held(host.Root)
}
