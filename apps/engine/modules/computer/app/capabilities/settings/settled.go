package settings

import "context"

// Behind is the state behind every write that had the turn when it was
// asked. Settled is false where the turn did not come in time, or a write was
// never read back and the file cannot be read now: the state may predate it.
type Behind struct {
	Shown
	Settled bool
}

// Settled waits for the turn until the caller's time ends and, after a write
// that was never read back, reads the file.
func (s *Capability) Settled(ctx context.Context) *Behind {
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return &Behind{}
	}
	defer s.turn.Unlock()
	read := s.readable()
	s.mu.Lock()
	defer s.mu.Unlock()
	return &Behind{
		Shown:   *s.shown(),
		Settled: read,
	}
}
