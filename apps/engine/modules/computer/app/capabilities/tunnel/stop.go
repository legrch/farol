package tunnel

// Stop asks the factory about a client left behind when no owner has been built.
func (c *Capability) Stop() error {
	c.mutex.Lock()
	c.stops++
	owner := c.owner
	c.mutex.Unlock()
	switch {
	case owner != nil:
		return owner.Stop()
	case c.deps.Factory != nil:
		return c.unowned()
	}
	return nil
}
