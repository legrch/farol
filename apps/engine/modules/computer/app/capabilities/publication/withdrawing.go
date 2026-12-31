package publication

// Withdrawing reports whether a withdrawal stands: no admission may claim then.
// Inactive does not report it, so that an admission which has claimed settles.
func (s *Capability) Withdrawing() bool {
	s.fence.Lock()
	defer s.fence.Unlock()
	return s.activation.Withdrawing
}
