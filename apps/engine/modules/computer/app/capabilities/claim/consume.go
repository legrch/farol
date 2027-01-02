package claim

// Consume rejects revoked, malformed and previously recorded IDs.
func (c *Capability) Consume(operationID string) error {
	_, err := c.claim(operationID, nil)
	return err
}
