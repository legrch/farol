package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// RecoverCommand removes, at the start of the app, the copies that an earlier
// run did not.
type RecoverCommand struct{}

type RecoverResult struct{}

// Recover leaves the copies of a task that is already held or being copied. One that cannot be
// done ends the taking in of files for this run.
func (s *Service) Recover(ctx context.Context, _ RecoverCommand) (*RecoverResult, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if s.held != nil || s.pending != nil {
		return nil, ErrUnavailable
	}
	if err := s.parts.Files.Sweep(ctx); err != nil {
		s.broken = true
		return nil, task.ErrStaging
	}
	return &RecoverResult{}, nil
}
