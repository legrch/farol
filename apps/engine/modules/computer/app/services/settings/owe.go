package settings

// Owe installs the journal check for an unfinished task. The first chosen
// Codex that needs the answer asks once, even without a publication.
func Owe(s *Service, unfinished func() bool) {
	s.mu.lock()
	defer s.mu.unlock()
	s.measured.owed = once(unfinished)
}

// once asks at the first call, and answers every other with what that was told.
func once(ask func() bool) func() bool {
	asking, asked, answer := make(gate, 1), false, false
	return func() bool {
		asking.lock()
		defer asking.unlock()
		if !asked {
			asked, answer = true, ask()
		}
		return answer
	}
}
