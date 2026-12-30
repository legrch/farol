package profile

import (
	"context"
	"testing"

	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

func TestActivateRunsBetweenTwoFences(t *testing.T) {
	ctx := context.Background()
	checkRound(t, "activate", func(w *Workflow) (bool, wf.Report, error) {
		out, err := w.Activate(ctx, ActivateCommand{Plan: workflowPlan("first")})
		if out == nil {
			return false, wf.Report{}, err
		}
		return true, out.Report, err
	})
}
