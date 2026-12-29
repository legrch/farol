package folder

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// CancelCommand drops the waiting preview.
type CancelCommand struct{ OperationID string }

// CancelResult is its answer.
type CancelResult struct{ Outcome }

// Cancel drops exactly the named preview.
func (s *Service) Cancel(_ context.Context, command CancelCommand) (*CancelResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	if s.preview == nil || s.preview.OperationID != command.OperationID {
		return &CancelResult{refused(rules.CodePreviewNotFound)}, nil
	}
	s.preview = nil
	return &CancelResult{done()}, nil
}
