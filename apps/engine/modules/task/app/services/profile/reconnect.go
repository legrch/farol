package profile

import (
	"context"

	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

type ReconnectCommand struct {
	WorkflowID string
	Budget     wf.Budget
}

type ReconnectResult struct{ Report wf.Report }

// Reconnect is observation only; stored plans and captured positive receipts
// cannot restore a Task/Chat admission or issue another callback after restart.
func (w *Workflow) Reconnect(ctx context.Context, c ReconnectCommand) (*ReconnectResult, error) {
	if err := w.stored(ctx, c.WorkflowID); err != nil {
		return nil, err
	}
	report, err := w.runner.Reconnect(ctx, c.WorkflowID, c.Budget)
	if closed := w.ready(ctx); closed != nil {
		return nil, closed
	}
	return &ReconnectResult{Report: report}, err
}
