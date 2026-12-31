package task

import (
	"context"
)

// RecoverCommand removes, at the start of the app, the copies that an earlier
// run did not.
type RecoverCommand struct{}

type RecoverResult struct{}

// Recover removes the copies that an earlier run left.
func (s *Service) Recover(ctx context.Context, _ RecoverCommand) (*RecoverResult, error) {
	if err := s.parts.Prepared.Recover(ctx); err != nil {
		return nil, err
	}
	return &RecoverResult{}, nil
}
