package tunnel

// Shut reports that the owner is being closed.
func (c *Capability) Shut() bool {
	c.mutex.lock()
	defer c.mutex.unlock()
	return c.shut
}
