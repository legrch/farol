package handoff

import (
	"context"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var resulting = invocation.Call[wire.TaskHandoffResultRequest, *task.HandoffResult]{
	Response: "TaskHandoffResult",
	Ended:    ended[wire.TaskHandoffResultRequest],
}

// Result answers the text that a turn ended with.
func (s *Server) Result(ctx context.Context, in *task.HandoffResultRequest) (*task.HandoffResult, error) {
	found, err := s.tasks.ReadHandoffResult(budgetcap.Ending(ctx, invocation.Ending(ctx)), handoffsvc.ReadHandoffResultCommand{
		TaskID:     in.GetTaskId(),
		DispatchID: in.GetDispatchId(),
	})
	if err != nil {
		return nil, err
	}
	return result(found), nil
}

func result(r *handoffsvc.ReadHandoffResultResult) *task.HandoffResult {
	return &task.HandoffResult{
		TaskId:     r.TaskID,
		DispatchId: r.DispatchID,
		Lifecycle:  string(r.Lifecycle),
		Retained:   r.Retained,
		Observed:   r.Observed,
		Text:       text(r.Text),
	}
}
