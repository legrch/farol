package guide

import "context"

type CloseCommand struct {
	// SealOnly lets the connection owner withdraw a pending start before the join.
	SealOnly bool
}

// Close prevents the next dispatch and waits for the current one to settle.
func (s *Service) Close(_ context.Context, cmd CloseCommand) error {
	s.mu.Lock()
	s.closed = true
	current := s.active
	s.mu.Unlock()
	if current != nil && !cmd.SealOnly {
		<-current.done
	}
	return nil
}
