package tunnel

// Root names the client's folder, false until the desktop named the host.
func (c *Capability) Root() (string, bool) {
	host, known := c.hosted()
	return host.Root, known
}
