package session

import "context"

// CheckSessionQuery reports whether the lifetime of the session is closed.
type CheckSessionQuery struct {
	Closed bool
}

type CheckSessionResult struct {
	Admitted bool
}

// CheckSession reports whether a fresh session may still be served: its lifetime is
// open and its claim still verifies. A closed lifetime is not asked for it. It
// does not wait for a close under way.
func (s *Service) CheckSession(_ context.Context, q CheckSessionQuery) (*CheckSessionResult, error) {
	return &CheckSessionResult{Admitted: !q.Closed && s.deps.Claim.Verify() == nil}, nil
}
