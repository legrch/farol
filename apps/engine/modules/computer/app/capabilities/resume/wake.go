package resume

// Wake lets the held runs and waits go on.
func (s *Capability) Wake() {
	s.mu.Lock()
	s.suspended = false
	s.mu.Unlock()
	s.poke()
}
