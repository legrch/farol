package resume

// Supersede leaves the connector to the owner: the launch resume starts
// nothing.
func (s *Capability) Supersede() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.superseded = true
}
