package start

// Launched ends the launch: no later automatic start takes the place of one that
// a lost core ran.
func (s *Capability) Launched() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.succeeds = false
}
