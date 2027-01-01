package handoff

// Wake resumes an open reader when the published selection changes. Opening
// always schedules the first look, so an earlier notification needs no queue.
func (c *Capability) Wake() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed && c.stopReading != nil {
		c.signal()
	}
}
