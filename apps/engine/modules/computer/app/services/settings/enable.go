package settings

import "context"

// EnableCommand says whether the measurements travel.
type EnableCommand struct{ On bool }

// EnableResult is its answer.
type EnableResult struct{}

// Enable lets the measurements travel. A launch that turned no task control on
// leaves them out of every publication.
func (s *Service) Enable(_ context.Context, command EnableCommand) (*EnableResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	s.measured.enabled = command.On
	return &EnableResult{}, nil
}
