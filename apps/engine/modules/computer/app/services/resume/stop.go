package resume

import "context"

// StopCommand is the owner's Stop of the connector.
type StopCommand struct{}

// StopResult is its answer.
type StopResult struct{}

// Stop takes the owner's Stop at once: it cancels the start of the run under
// way and returns when that drain or start has ended. No run that had begun
// starts anything afterwards. The caller then runs the ordinary Stop, and calls
// Stopped once it was answered, also where this returned an error.
func (s *Service) Stop(ctx context.Context, _ StopCommand) (*StopResult, error) {
	s.mu.lock()
	s.stopping++
	s.stops++
	s.superseded = true
	under := s.part
	s.mu.unlock()
	if under == nil {
		return &StopResult{}, nil
	}
	under.cancel()
	select {
	case <-under.done:
		return &StopResult{}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
