package publication

// Active reports whether fence is the active revision of an unexhausted
// fence.
func (s *Capability) Active(fence uint64) bool {
	s.fence.Lock()
	defer s.fence.Unlock()
	return s.current(fence)
}
