package resume

import "context"

// Stop takes the owner's Stop at once: it cancels the start of the run under
// way and returns when that drain or start has ended. No run that had begun
// starts anything afterwards. The caller then runs the ordinary Stop, and calls
// Stopped once it was answered, also where this returned an error.
func (s *Capability) Stop(ctx context.Context) error {
	s.mu.Lock()
	s.stopping++
	s.stops++
	s.superseded = true
	under := s.part
	s.mu.Unlock()
	if under == nil {
		return nil
	}
	under.cancel()
	select {
	case <-under.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
