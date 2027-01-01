package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// CancelCommand drops the waiting preview.
type CancelCommand struct{ OperationID string }

// CancelResult is its answer.
type CancelResult struct{ connector.Outcome }

// Cancel drops exactly the named preview.
func (s *Service) Cancel(_ context.Context, cmd CancelCommand) (*CancelResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.preview == nil || s.preview.OperationID != cmd.OperationID {
		return &CancelResult{connector.Declined(folder.CodePreviewNotFound)}, nil
	}
	s.preview = nil
	return &CancelResult{connector.Succeeded()}, nil
}
