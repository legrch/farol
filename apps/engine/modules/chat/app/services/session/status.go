package session

import "context"

// ReadSessionStatusResult reports that an earlier session left a command whose outcome is
// unknown.
type ReadSessionStatusResult struct {
	Interrupted bool
}

// ReadSessionStatus tells what an earlier session left behind. It does not wait for a
// close under way.
func (s *Service) ReadSessionStatus(context.Context) (*ReadSessionStatusResult, error) {
	return &ReadSessionStatusResult{Interrupted: s.deps.History.Interrupted()}, nil
}
