package handoff

import (
	"context"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

// stopping is the call of both stops: that of a connector and that of the owner.
var stopping = invocation.Call[wire.TaskHandoffStop, *task.HandoffStopped]{
	Response: "TaskHandoffStopped",
	Ended:    ended[wire.TaskHandoffStop],
	Status:   certain[*task.HandoffStopped],
}

// Stop stops the turn at work.
func (s *Server) Stop(ctx context.Context, in *task.HandoffStop) (*task.HandoffStopped, error) {
	done, err := s.tasks.StopHandoff(budgetcap.Ending(ctx, invocation.Ending(ctx)), handoffsvc.StopHandoffCommand{
		OperationID:    invocation.Operation(ctx),
		DeadlineMillis: in.GetDeadlineMillis(),
		TaskID:         in.GetTaskId(),
		DispatchID:     in.GetDispatchId(),
	})
	if err != nil {
		return nil, err
	}
	return stopped(done), nil
}

func stopped(r *handoffsvc.StopHandoffResult) *task.HandoffStopped {
	return &task.HandoffStopped{
		TaskId:    r.TaskID,
		Receipt:   receipt(r.Receipt),
		Requested: r.Requested,
		Ended:     r.Ended,
	}
}
