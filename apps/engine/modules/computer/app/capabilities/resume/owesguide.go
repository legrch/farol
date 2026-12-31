package resume

// OwesGuide looks at the right to resume without taking it.
func (s *Capability) OwesGuide() bool {
	s.mu.lock()
	defer s.mu.unlock()
	return !s.closed && s.stopping == 0 && s.endedBy == byChange
}
