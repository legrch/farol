package resume

// Suspend holds every run and wait until Wake. A run under way goes on.
func (s *Capability) Suspend() {
	s.mu.lock()
	s.suspended = true
	s.suspensions++
	s.mu.unlock()
	s.poke()
}
