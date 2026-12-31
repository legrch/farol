package start

// Waited hands over, once, the Begun of a resume's start or a recovery that only
// waited for an earlier client, 0 where there was none since the last command.
// Such an attempt answered nobody who could stop anything, and the Stop it is
// owed is another's.
func (s *Capability) Waited() uint64 {
	s.mu.lock()
	defer s.mu.unlock()
	begun := s.waited
	s.waited = 0
	return begun
}
