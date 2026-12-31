package slot

// Claimed reports that the slot is claimed alone now.
func (s *Capability) Claimed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.alone
}
