package resume

import "context"

// CloseCommand ends the service.
type CloseCommand struct{}

// CloseResult says that nothing of it is left running.
type CloseResult struct{}

// Close ends every wait, cancels the check or start under way and joins the
// goroutine; a drain under way is finished first. No run starts after it. It may
// be called again. Ending ctx ends the waiting, not the close.
func (s *Service) Close(ctx context.Context, _ CloseCommand) (*CloseResult, error) {
	// Closed and cancelled are one step: whoever takes mu and finds the service
	// closed finds the start under way already cancelled. Cancelling calls
	// nothing that takes mu.
	s.mu.lock()
	s.closed = true
	s.cancel()
	s.mu.unlock()
	s.poke()
	select {
	case <-s.ended:
		return &CloseResult{}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
