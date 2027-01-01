package connector

// ValidLifecycleRoot applies the composed profile path rule.
func (c Codec) ValidLifecycleRoot(path string) bool {
	return c.LifecycleRoot(path)
}
