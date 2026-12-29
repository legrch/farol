package resume

import "context"

// SuspendCommand says the machine goes to sleep.
type SuspendCommand struct{}

// SuspendResult is its answer.
type SuspendResult struct{}

// Suspend holds every run and wait until Wake. A run under way goes on.
func (s *Service) Suspend(context.Context, SuspendCommand) (*SuspendResult, error) {
	s.mu.lock()
	s.suspended = true
	s.suspensions++
	s.mu.unlock()
	s.poke()
	return &SuspendResult{}, nil
}
