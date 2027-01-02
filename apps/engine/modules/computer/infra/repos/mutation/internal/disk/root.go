package disk

// Root is a physical storage binding from trusted composition, not a request,
// workspace approval, restored task or path discovered from old state.
type Root struct {
	Path     string
	Device   uint64
	Inode    uint64
	OwnerUID uint32
}
