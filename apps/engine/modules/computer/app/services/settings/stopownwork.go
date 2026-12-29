package settings

import "context"

// StopOwnWorkCommand ends what the service does by itself, for a runtime that
// retires or closes.
type StopOwnWorkCommand struct{}

// StopOwnWorkResult says that none of it is under way.
type StopOwnWorkResult struct{}

// StopOwnWork refuses every later Restore and check of the chosen Codex, joins the
// Restore under way and gives the check up, which ends its program, and joins that
// too: once it returned nothing is published, measured or shown by itself. Ending
// ctx ends the waiting, not the refusal. The caller may not hold the turn.
func (s *Service) StopOwnWork(ctx context.Context, _ StopOwnWorkCommand) (*StopOwnWorkResult, error) {
	s.mu.lock()
	s.stopped = true
	restoring, probing := s.restoring, s.probing
	s.mu.unlock()
	if probing.end != nil {
		probing.end()
	}
	for _, over := range []chan struct{}{restoring, probing.over} {
		if over == nil {
			continue
		}
		select {
		case <-over:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &StopOwnWorkResult{}, nil
}
