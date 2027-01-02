package browse

// Ready reports a workspace on the disk to read.
func (c *Capability) Ready() bool {
	return c.d.Native != nil && c.d.Native.NativeFolders() != nil
}
