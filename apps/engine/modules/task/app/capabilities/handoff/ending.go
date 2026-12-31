package handoff

// Ending says that the end of the handoff began.
func (c *Capability) Ending() bool {
	c.mu.lock()
	defer c.mu.unlock()
	return c.closed
}
