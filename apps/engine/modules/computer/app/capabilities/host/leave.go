package host

// Leave ends an entry. An operation that is not entered is no error.
func (c *Capability) Leave(operation string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, operation)
}
