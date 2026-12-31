package command

// Ready reports that the root has a ledger that can be read and a journal now.
func (r *Capability) Ready() bool {
	if r == nil {
		return false
	}
	c, _ := r.read()
	return c.ready()
}
