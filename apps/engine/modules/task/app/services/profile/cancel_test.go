package profile

import (
	"context"
	"testing"

	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

func TestCancelRunsBetweenTwoFences(t *testing.T) {
	ctx := context.Background()
	checkRound(t, "cancel", func(w *Workflow) (bool, wf.Report, error) {
		out, err := w.Cancel(ctx, CancelCommand{WorkflowID: "workflow"})
		if out == nil {
			return false, wf.Report{}, err
		}
		return true, out.Report, err
	})
}
