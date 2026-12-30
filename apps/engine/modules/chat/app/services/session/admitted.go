package session

import "context"

// AdmittedQuery reports whether the lifetime of the session is closed.
type AdmittedQuery struct{ Closed bool }

type AdmittedResult struct{ Admitted bool }

// Admitted reports whether a fresh session may still be served: its lifetime is
// open and its claim still verifies. A closed lifetime is not asked for it. It
// does not wait for a close under way.
func (s *Service) Admitted(_ context.Context, query AdmittedQuery) (*AdmittedResult, error) {
	return &AdmittedResult{Admitted: !query.Closed && s.deps.Claim.Verify() == nil}, nil
}
