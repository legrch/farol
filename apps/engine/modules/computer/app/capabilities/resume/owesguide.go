package resume

// OwesGuide looks at the right to resume without taking it.
func (s *Capability) OwesGuide() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && s.stopping == 0 && s.endedBy == byChange
}
