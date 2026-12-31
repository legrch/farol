package write

// Ready reports this root's own ledger, readable now.
func (c *Capability) Ready() bool {
	return c.view() != nil
}
