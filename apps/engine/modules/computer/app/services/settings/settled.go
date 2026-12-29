package settings

import "context"

// SettledQuery asks for the document once no write of it is under way.
type SettledQuery struct{}

// SettledResult is the state behind every write that had the turn when it was
// asked. Settled is false where the turn did not come in time, or a write was
// never read back and the file cannot be read now: the state may predate it.
type SettledResult struct {
	SnapshotResult
	Settled bool
}

// Settled waits for the turn until the caller's time ends and, after a write
// that was never read back, reads the file.
func (s *Service) Settled(ctx context.Context, _ SettledQuery) (*SettledResult, error) {
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return &SettledResult{}, nil
	}
	defer s.turn.unlock()
	read := s.readable()
	s.mu.lock()
	defer s.mu.unlock()
	return &SettledResult{SnapshotResult: *s.shown(), Settled: read}, nil
}
