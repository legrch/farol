package host

// Leave ends an entry. An operation that is not entered is no error.
func (c *Capability) Leave(operation string) {
	c.mu.lock()
	defer c.mu.unlock()
	delete(c.entries, operation)
}
