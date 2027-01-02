package settings

import "context"

// StopOwnWork ends what the owner does by itself, for a runtime that retires or
// closes. It refuses every later Restore and check of the chosen Codex, joins the
// Restore under way and gives the check up, which ends its program, and joins that
// too: once it returned nothing is published, measured or shown by itself. Ending
// ctx ends the waiting, not the refusal. The caller may not hold the turn.
func (s *Capability) StopOwnWork(ctx context.Context) error {
	s.deps.Claude.Retire()
	s.mu.Lock()
	s.stopped = true
	restoring, probing := s.restoring, s.probing
	s.mu.Unlock()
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
			return ctx.Err()
		}
	}
	return nil
}
