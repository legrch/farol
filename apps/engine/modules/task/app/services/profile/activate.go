package profile

import (
	"context"

	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

type ActivateCommand struct {
	Plan   wf.Plan
	Budget wf.Budget
}

type ActivateResult struct{ Report wf.Report }

// Activate runs one round over a plan of captured Tasks. A withdrawal during the
// round is reported instead of the round's own answer.
func (w *Workflow) Activate(ctx context.Context, c ActivateCommand) (*ActivateResult, error) {
	if err := w.ready(ctx); err != nil {
		return nil, err
	}
	plan, err := w.admit(c.Plan)
	if err != nil {
		return nil, err
	}
	report, err := w.runner.Activate(ctx, plan, c.Budget)
	if closed := w.ready(ctx); closed != nil {
		return nil, closed
	}
	return &ActivateResult{Report: report}, err
}
