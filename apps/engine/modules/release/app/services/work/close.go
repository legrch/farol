package work

import "context"

// CloseCommand ends the service.
type CloseCommand struct{}

// CloseResult is empty: no work runs and none begins.
type CloseResult struct{}

// Close stops the work and waits for it, for a bounded time of its own. What it
// leaves on disk is judged at the next start, as after a crash.
func (s *Service) Close(context.Context, CloseCommand) (*CloseResult, error) {
	s.Gate.Lock()
	s.shut = true
	works := []*work{s.last, s.aside}
	s.Gate.Unlock()
	for _, one := range works {
		if one != nil {
			one.stop()
		}
	}
	late, stop := s.Timers.Timer(s.bound)
	defer stop()
	for _, one := range works {
		if one == nil {
			continue
		}
		select {
		case <-one.done:
		case <-late:
			return nil, ErrStillWorking
		}
	}
	return &CloseResult{}, nil
}
