package host

// Quiet holds tasks and edits off until release; false where something is under
// way or nothing is admitted. It takes the desktop's quiet in the one step that
// entries are taken in: it stands only where no task, edit or configuration
// request is under way, and while it stands nothing enters. Pushes are taken
// all the same, a Quit's included.
func (c *Capability) Quiet() (release func(), ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	held := c.held.Configuring || len(c.entries) > 0
	if held || c.closed() {
		return nil, false
	}
	c.quiet++
	return c.once(func() { c.quiet-- }), true
}
