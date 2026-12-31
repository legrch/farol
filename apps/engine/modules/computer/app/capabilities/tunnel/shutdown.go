package tunnel

// Shutdown takes no more work and ends the client. stop ends the calls that wait
// for it, between the two. A second one asks the owner again and answers what
// the owner says.
func (c *Capability) Shutdown(stop func()) error {
	c.mutex.lock()
	c.shut = true
	c.stops++
	owner := c.owner
	c.mutex.unlock()
	stop()
	if owner != nil {
		return owner.Shutdown()
	}
	return nil
}
