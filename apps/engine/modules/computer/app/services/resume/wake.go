package resume

import "context"

// WakeCommand says the machine woke.
type WakeCommand struct{}

// WakeResult is its answer.
type WakeResult struct{}

// Wake lets the held runs and waits go on.
func (s *Service) Wake(context.Context, WakeCommand) (*WakeResult, error) {
	s.mu.lock()
	s.suspended = false
	s.mu.unlock()
	s.poke()
	return &WakeResult{}, nil
}
