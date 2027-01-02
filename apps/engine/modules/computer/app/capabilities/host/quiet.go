package host

// Quiet holds tasks off until release; nil where something is under
// way or nothing is admitted. It takes the desktop's quiet in the one step that
// entries are taken in: it stands only where no task or configuration
// request is under way, and while it stands nothing enters. Pushes are taken
// all the same, a Quit's included.
func (c *Capability) Quiet() func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	held := c.held.Configuring || len(c.entries) > 0
	if held || c.closed() {
		return nil
	}
	c.quiet++
	return c.once(func() { c.quiet-- })
}
