package audit

import "context"

// FlushCommand is a writer's last counters.
type FlushCommand struct {
	Writer   string
	Counters []byte
}

// FlushResult reports whether the counters were stored.
type FlushResult struct{ Saved bool }

// Flush stores what is left of a writer. Every append is on disk when it is
// answered, so there is nothing else to wait for than the gate.
func (s *Service) Flush(ctx context.Context, command FlushCommand) (*FlushResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	// Both are tried: the writer's counts and the log's own, which may be owed.
	kept := s.keep(command.Writer, command.Counters)
	published := s.publish()
	return &FlushResult{Saved: kept && published}, nil
}

// Flush is that of the log. The background work goes on.
func (l *Lifetime) Flush(ctx context.Context, command FlushCommand) (*FlushResult, error) {
	return writing(ctx, l.calls, func(ctx context.Context, _ func() bool) (*FlushResult, error) { return l.Log.Flush(ctx, command) })
}
