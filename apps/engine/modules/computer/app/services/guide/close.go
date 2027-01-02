package guide

import "context"

type CloseGuideCommand struct {
	// SealOnly lets the connection owner withdraw a pending start before the join.
	SealOnly bool
}

// CloseGuide prevents the next dispatch and waits for the current one to settle.
func (s *Service) CloseGuide(_ context.Context, cmd CloseGuideCommand) error {
	s.mu.Lock()
	s.closed = true
	current := s.active
	s.mu.Unlock()
	if current != nil && !cmd.SealOnly {
		<-current.done
	}
	return nil
}
