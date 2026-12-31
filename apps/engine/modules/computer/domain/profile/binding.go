package profile

// Binding is what an opened profile is bound by: its identifier, its root and
// the device and inode that root had when it was opened.
type Binding struct {
	ProfileID, Root string
	Device, Inode   uint64
}
