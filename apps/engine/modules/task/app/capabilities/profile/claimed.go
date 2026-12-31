package profile

func (c *Capability) Claimed(operationID string) bool {
	c.d.Gate.Lock()
	defer c.d.Gate.Unlock()
	return c.callers[operationID] != nil
}
