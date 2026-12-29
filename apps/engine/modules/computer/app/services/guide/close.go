package guide

import "context"

type CloseCommand struct {
	// SealOnly lets the connection owner withdraw a pending start before the join.
	SealOnly bool
}
type CloseResult struct{}

// Close prevents the next dispatch and waits for the current one to settle.
func (s *Service) Close(_ context.Context, command CloseCommand) (*CloseResult, error) {
	s.lock()
	s.closed = true
	current := s.active
	s.unlock()
	if current != nil && !command.SealOnly {
		<-current.done
	}
	return &CloseResult{}, nil
}
