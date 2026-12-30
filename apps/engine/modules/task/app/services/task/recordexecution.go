package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// RecordExecutionCommand carries one provider-observed execution event.
type RecordExecutionCommand struct{ Event task.ExecutionEvent }

// RecordExecutionResult acknowledges that the event was accepted or ignored as late metadata.
type RecordExecutionResult struct{}

// RecordExecution is a trusted selected-provider sink, not a public caller tool.
// No event can settle a mutation or replace deterministic terminal evidence.
func (s *Service) RecordExecution(ctx context.Context, cmd RecordExecutionCommand) (*RecordExecutionResult, error) {
	if err := s.recordExecution(ctx, cmd.Event); err != nil {
		return nil, err
	}
	return &RecordExecutionResult{}, nil
}
