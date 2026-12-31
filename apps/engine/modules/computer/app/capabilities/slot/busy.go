package slot

// Busy reports that somebody holds the slot now.
func (s *Capability) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy()
}
