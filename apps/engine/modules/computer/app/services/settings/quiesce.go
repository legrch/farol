package settings

import "context"

// QuiesceCommand ends every wait, for a retiring runtime.
type QuiesceCommand struct{}

// QuiesceResult is its answer.
type QuiesceResult struct{}

// Quiesce releases the waiting calls; later ones answer at once.
func (s *Service) Quiesce(context.Context, QuiesceCommand) (*QuiesceResult, error) {
	s.mu.lock()
	s.quiet = true
	s.mark()
	s.mu.unlock()
	return &QuiesceResult{}, nil
}
