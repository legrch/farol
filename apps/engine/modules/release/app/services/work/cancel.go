package work

import "context"

// CancelCommand says what to give up: the sweep, or else what is on the network.
type CancelCommand struct{ Sweep bool }

// CancelResult is empty: what was named is given up.
type CancelResult struct{}

// Cancel gives up a search or a transfer and every later one: the desktop is
// about to end. A package that is being judged is judged to its end. With Sweep it
// ends the sweep under way and every later one instead.
func (s *Service) Cancel(ctx context.Context, command CancelCommand) (*CancelResult, error) {
	if command.Sweep {
		return s.endSweep(ctx)
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	s.cancelled = true
	if w := s.last; w != nil && w.online && !w.verified {
		w.stop()
	}
	return &CancelResult{}, nil
}

// endSweep agrees only once no sweep runs and none can begin: an update waits for
// that, also when it never learned that a sweep had begun.
func (s *Service) endSweep(ctx context.Context) (*CancelResult, error) {
	s.Gate.Lock()
	s.swept = true
	w := s.aside
	s.Gate.Unlock()
	if w == nil {
		return &CancelResult{}, nil
	}
	w.stop()
	late, stop := s.Timers.Timer(s.bound)
	defer stop()
	select {
	case <-w.done:
		return &CancelResult{}, nil
	case <-late:
	case <-ctx.Done():
	}
	return nil, ErrBusy
}
