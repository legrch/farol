package selection

// WithRoute binds the host and private scratch of one current read.
func (s AuthoritySnapshot) WithRoute(hostID, scratch string) AuthoritySnapshot {
	return s.rebound(func(x *Selection) { x.Binding.HostID, x.ScratchRoot = hostID, scratch })
}
