package task

import (
	"context"
)

// RecoverTask removes the copies that an earlier run left.
func (s *Service) RecoverTask(ctx context.Context) error {
	return s.parts.Prepared.Recover(ctx)
}
