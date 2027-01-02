package tunnel

// Stop asks the factory about a client left behind when no owner has been built.
func (c *Capability) Stop() error {
	c.mutex.Lock()
	c.stops++
	owner := c.owner
	c.mutex.Unlock()
	if owner != nil {
		return owner.Stop()
	}
	return c.unowned()
}
