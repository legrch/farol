package tunnel

import "context"

// RunningQuery asks whether a client is under way.
type RunningQuery struct{}

// RunningResult says whether one is.
type RunningResult struct{ Running bool }

// Running reports a tunnel client under way, as the folder commands ask before
// they withdraw or verify a folder. Without an owner there is none, as where no
// tunnel was joined at all.
func (s *Service) Running(context.Context, RunningQuery) (*RunningResult, error) {
	owner := s.held()
	return &RunningResult{Running: owner != nil && owner.State().Running}, nil
}
