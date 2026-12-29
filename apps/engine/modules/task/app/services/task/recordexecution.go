package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// RecordExecution is a trusted selected-provider sink, not a public caller tool.
// No event can settle a mutation or replace deterministic terminal evidence.
func (s *Service) RecordExecution(ctx context.Context, cmd RecordExecutionCommand) (*RecordExecutionResult, error) {
	if err := s.recordExecution(ctx, cmd.Event); err != nil {
		return nil, err
	}
	return &RecordExecutionResult{}, nil
}

// RecordExecutionCommand carries one provider-observed execution event.
type RecordExecutionCommand struct{ Event task.ExecutionEvent }

// RecordExecutionResult acknowledges that the event was accepted or ignored as late metadata.
type RecordExecutionResult struct{}

func (s *Service) recordExecution(ctx context.Context, e task.ExecutionEvent) error {
	if !task.ID(e.RunID) || !task.ID(e.DispatchID) || s.owned != nil && e.RunID != s.selected.TaskID {
		return task.ErrInvalid
	}
	op, err := s.journal.Lookup(ctx, e.DispatchID)
	if err != nil {
		return task.ErrUnknown
	}
	if op == nil {
		return task.ErrNotFound
	}
	if op.Intent.TaskID != e.RunID || !e.Valid(op.Intent.Binding.Provider) || e.Sequence != 0 || op.Intent.Action != task.Create && op.Intent.Action != task.Continue && op.Intent.Action != task.Resume {
		return task.ErrIdentity
	}
	ref := op.Lineage
	if op.Settled && op.Receipt.State == task.Known {
		ref = op.Receipt.Reference
	}
	if ref != e.Reference {
		return task.ErrIdentity
	}
	if op.Settled && op.Receipt.State != task.Known {
		return task.ErrState
	}
	if err := s.recheck(ctx, op.Intent.Binding); err != nil {
		return err
	}
	if op.Settled && op.Receipt.Lifecycle.Terminal() {
		return nil // Ignore exact late metadata AFTER authority recheck.
	}
	if err := s.journal.RecordEvent(ctx, e); err != nil {
		s.fence()
		return err
	}
	return s.recheck(ctx, op.Intent.Binding)
}
