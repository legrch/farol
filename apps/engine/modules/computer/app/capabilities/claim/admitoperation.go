package claim

// AdmitOperation checks the admission bar under the same gate as the claim.
func (c *Capability) AdmitOperation(id string) (bool, error) {
	return c.claim(id, c.bar)
}
