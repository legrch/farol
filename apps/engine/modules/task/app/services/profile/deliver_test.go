package profile

import (
	"context"
	"testing"

	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

func TestDeliverRunsBetweenTwoFences(t *testing.T) {
	ctx := context.Background()
	checkRound(t, "deliver", func(w *Workflow) (bool, wf.Report, error) {
		out, err := w.Deliver(ctx, DeliverCommand{WorkflowID: "workflow"})
		if out == nil {
			return false, wf.Report{}, err
		}
		return true, out.Report, err
	})
}
