package resume

// Wake lets the held runs and waits go on.
func (s *Capability) Wake() {
	s.mu.lock()
	s.suspended = false
	s.mu.unlock()
	s.poke()
}
