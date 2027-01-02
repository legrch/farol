package settings

// Changed is taken before Current so a writer cannot slip between reading
// the grant and subscribing to its successor.
func (s *Capability) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claudeChanged == nil {
		s.claudeChanged = make(chan struct{})
	}
	return s.claudeChanged
}

func (s *Capability) signalClaude() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claudeChanged != nil {
		close(s.claudeChanged)
		s.claudeChanged = nil
	}
}
