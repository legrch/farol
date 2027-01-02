package task

import (
	"context"
)

// RecoverCommand removes, at the start of the app, the copies that an earlier
// run did not.
type RecoverCommand struct{}

// Recover removes the copies that an earlier run left.
func (s *Service) Recover(ctx context.Context, _ RecoverCommand) error {
	return s.parts.Prepared.Recover(ctx)
}
