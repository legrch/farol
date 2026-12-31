package start

// Launched ends the launch: no later automatic start takes the place of one that
// a lost core ran.
func (s *Service) Launched() {
	s.mu.lock()
	defer s.mu.unlock()
	s.succeeds = false
}
