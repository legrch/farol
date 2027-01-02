package session

import "context"

type StatusQuery struct{}

// StatusResult reports that an earlier session left a command whose outcome is
// unknown.
type StatusResult struct {
	Interrupted bool
}

// Status tells what an earlier session left behind. It does not wait for a
// close under way.
func (s *Service) Status(context.Context, StatusQuery) (*StatusResult, error) {
	return &StatusResult{Interrupted: s.deps.History.Interrupted()}, nil
}
