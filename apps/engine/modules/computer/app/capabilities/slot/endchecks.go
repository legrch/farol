package slot

// EndChecks ends every hold that lasts between calls and tells each. A call of
// a check that runs now keeps its claim: it ends by itself.
func (s *Capability) EndChecks() {
	s.mu.Lock()
	ended := s.holds
	s.holds = nil
	s.mu.Unlock()
	for hold := range ended {
		hold.ended()
	}
}
