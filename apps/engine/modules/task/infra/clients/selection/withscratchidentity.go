package selection

// WithScratchIdentity names the directory the scratch owner qualified.
func (s AuthoritySnapshot) WithScratchIdentity(device, inode uint64) AuthoritySnapshot {
	return s.rebound(func(x *Selection) { x.ScratchDevice, x.ScratchInode = device, inode })
}
