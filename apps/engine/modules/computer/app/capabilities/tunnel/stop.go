package tunnel

// Stop ends the tunnel. Without an owner there is none to end, and UnownedAt
// answers for one that was left.
func (c *Capability) Stop() error {
	c.mutex.lock()
	c.stops++
	owner := c.owner
	c.mutex.unlock()
	switch {
	case owner != nil:
		return owner.Stop()
	case c.deps.UnownedAt != nil:
		return c.unowned()
	}
	return nil
}
