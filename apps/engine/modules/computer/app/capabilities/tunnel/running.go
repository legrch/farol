package tunnel

// Running reports a tunnel client under way, as the folder commands ask before
// they withdraw or verify a folder. Without an owner there is none.
func (c *Capability) Running() bool {
	owner := c.held()
	return owner != nil && owner.State().Running
}
