package tunnel

// Shut reports that the owner is being closed.
func (c *Capability) Shut() bool {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.shut
}
