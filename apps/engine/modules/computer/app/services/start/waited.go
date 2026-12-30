package start

import "context"

// WaitedCommand takes what an attempt of Farol's own left to settle.
type WaitedCommand struct{}

// WaitedResult is the Begun of a resume's start or a recovery that only waited
// for an earlier client, 0 where there was none since the last command.
type WaitedResult struct{ Begun uint64 }

// Waited hands it over once. Such an attempt answered nobody who could stop
// anything, and the Stop it is owed is another's.
func (s *Service) Waited(context.Context, WaitedCommand) (*WaitedResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	begun := s.waited
	s.waited = 0
	return &WaitedResult{Begun: begun}, nil
}
