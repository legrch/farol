package profile

import (
	"context"

	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

type DeliverCommand struct{ WorkflowID string }

type DeliverResult struct{ Report wf.Report }

func (w *Workflow) Deliver(ctx context.Context, c DeliverCommand) (*DeliverResult, error) {
	if err := w.stored(ctx, c.WorkflowID); err != nil {
		return nil, err
	}
	report, err := w.runner.Deliver(ctx, c.WorkflowID)
	if closed := w.ready(ctx); closed != nil {
		return nil, closed
	}
	return &DeliverResult{Report: report}, err
}
