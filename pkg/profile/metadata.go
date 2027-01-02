package profile

// Metadata is the identity and permission subset of a stat result that
// qualification compares. Times, sizes and link counts are deliberately absent.
type Metadata struct {
	Device uint64
	Inode  uint64
	UID    uint32
	Mode   uint32
}

// DirectoryType is the S_IFDIR file type bits.
const DirectoryType uint32 = 0040000

// Same reports whether a and b name the same object (device and inode).
func Same(a, b Metadata) bool {
	return a.Device == b.Device && a.Inode == b.Inode
}

// DirectoryValid reports whether m is a directory this user may rely on. A
// private directory is owned by uid with mode exactly 0700; otherwise it is an
// ancestor.
func DirectoryValid(m Metadata, uid uint32, private bool) bool {
	if m.Device == 0 || m.Inode == 0 || m.Mode&0170000 != DirectoryType {
		return false
	}
	if private {
		return m.UID == uid && m.Mode&07777 == 0700
	}
	// Ancestors can belong to root or the effective user, but another user or a
	// writable shared ancestor cannot replace entries in the selected chain.
	return (m.UID == 0 || m.UID == uid) && m.Mode&0022 == 0 && m.Mode&07000 == 0
}
