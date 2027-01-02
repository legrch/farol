package claude

// Retirement can interrupt a writer waiting for the Store. Its empty value
// wins every race with a publication, including one that started from nil.
var retired = &Choices{}

// Retire refuses new reads at once, for a lost writer or a retiring runtime,
// even while an earlier callback holds the Store. It is irreversible: no writer
// can replace this marker.
func (c *Capability) Retire() {
	if value := c.deps.Pointer; value.Load() != retired {
		value.Store(retired)
		c.signal()
	}
}
