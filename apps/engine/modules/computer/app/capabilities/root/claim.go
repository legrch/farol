package root

// Claim consumes one ingress operation ID for this backend lifetime.
func (c *Capability[M]) Claim(operation string) error {
	return c.d.Claim.Consume(operation)
}
