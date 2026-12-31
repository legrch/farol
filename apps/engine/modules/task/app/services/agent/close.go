package agent

import "context"

type CloseCommand struct{}

type CloseResult struct{}

// Close ends the preparation under way and waits for it. Every later call is
// refused.
func (s *Service) Close(context.Context, CloseCommand) (*CloseResult, error) {
	s.mu.lock()
	s.end()
	shared := s.flight
	s.mu.unlock()
	if shared != nil {
		<-shared.done
	}
	return &CloseResult{}, nil
}
