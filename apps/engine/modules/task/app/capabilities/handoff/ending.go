package handoff

// Ending says that the end of the handoff began.
func (c *Capability) Ending() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}
