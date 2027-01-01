package resume

// Suspend holds every run and wait until Wake. A run under way goes on.
func (s *Capability) Suspend() {
	s.mu.Lock()
	s.suspended = true
	s.suspensions++
	s.mu.Unlock()
	s.poke()
}
