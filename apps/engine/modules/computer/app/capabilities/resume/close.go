package resume

import "context"

// Close ends every wait, cancels the check or start under way and joins the
// goroutine; a drain under way is finished first. No run starts after it. It may
// be called again. Ending ctx ends the waiting, not the close.
func (s *Capability) Close(ctx context.Context) error {
	// Closed and cancelled are one step: whoever takes mu and finds the service
	// closed finds the start under way already cancelled. Cancelling calls
	// nothing that takes mu.
	s.mu.Lock()
	s.closed = true
	s.cancel()
	s.mu.Unlock()
	s.poke()
	select {
	case <-s.ended:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
