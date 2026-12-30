package profile

import (
	"context"
	"testing"

	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

func TestReconnectRunsBetweenTwoFences(t *testing.T) {
	ctx := context.Background()
	checkRound(t, "reconnect", func(w *Workflow) (bool, wf.Report, error) {
		out, err := w.Reconnect(ctx, ReconnectCommand{WorkflowID: "workflow"})
		if out == nil {
			return false, wf.Report{}, err
		}
		return true, out.Report, err
	})
}
