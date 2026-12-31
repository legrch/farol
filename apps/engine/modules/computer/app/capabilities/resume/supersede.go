package resume

// Supersede leaves the connector to the owner: the launch resume starts
// nothing.
func (s *Capability) Supersede() {
	s.mu.lock()
	defer s.mu.unlock()
	s.superseded = true
}
