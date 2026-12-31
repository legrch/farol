package publication

// Inactive reports whether fence is the exact current nonzero revision of
// an unexhausted, withdrawn fence: the only state a publication or an
// admission may start from.
func (s *Capability) Inactive(fence uint64) bool {
	s.fence.Lock()
	defer s.fence.Unlock()
	return s.activation.Inactive(fence)
}
