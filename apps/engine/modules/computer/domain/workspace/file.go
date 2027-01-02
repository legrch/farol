package workspace

// Root is a folder's path with the device and inode it had when it was measured.
type Root struct {
	Path   string
	Device string
	Inode  string
}

// Range is the window of a file that one read asks for.
type Range struct {
	Offset uint64
	Length uint32
}

// Page is the window of a file that one read shows. NextOffset is nil at its end.
type Page struct {
	Offset     uint64
	Size       uint64
	NextOffset *uint64
}

// Clone is a copy that shares nothing with p, nil of none.
func (p *Page) Clone() *Page {
	if p == nil {
		return nil
	}
	copy := *p
	if p.NextOffset != nil {
		copy.NextOffset = new(*p.NextOffset)
	}
	return &copy
}
