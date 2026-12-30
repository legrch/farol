package profile

import (
	"context"

	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

type CancelCommand struct{ WorkflowID string }

type CancelResult struct{ Report wf.Report }

func (w *Workflow) Cancel(ctx context.Context, c CancelCommand) (*CancelResult, error) {
	if err := w.stored(ctx, c.WorkflowID); err != nil {
		return nil, err
	}
	report, err := w.runner.Cancel(ctx, c.WorkflowID)
	if closed := w.ready(ctx); closed != nil {
		return nil, closed
	}
	return &CancelResult{Report: report}, err
}
