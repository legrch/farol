package tunnel

// Closing says that the tunnel is about to be ended, or is not after all.
func (c *Capability) Closing(closing bool) {
	if owner := c.held(); owner != nil {
		owner.Closing(closing)
	}
}
