package start

import "context"

// LaunchedCommand says that the launch started what it was to start, or nothing.
type LaunchedCommand struct{}

// LaunchedResult is its answer.
type LaunchedResult struct{}

// Launched ends the launch: no later automatic start takes the place of one that
// a lost core ran.
func (s *Service) Launched(context.Context, LaunchedCommand) (*LaunchedResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	s.succeeds = false
	return &LaunchedResult{}, nil
}
