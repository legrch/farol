package handoff

import (
	"context"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

// stopping is the call of both stops: that of a connector and that of the owner.
var stopping = invocation.Call[wire.TaskHandoffStop, *taskv1.HandoffStopped]{
	Response: "TaskHandoffStopped",
	Ended:    ended[wire.TaskHandoffStop],
	Status:   certain[*taskv1.HandoffStopped],
}

// Stop stops the turn at work.
func (s *Server) Stop(ctx context.Context, in *taskv1.HandoffStop) (*taskv1.HandoffStopped, error) {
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

func stopped(r *handoffsvc.StopHandoffResult) *taskv1.HandoffStopped {
	return &taskv1.HandoffStopped{
		TaskId:    r.TaskID,
		Receipt:   receipt(r.Receipt),
		Requested: r.Requested,
		Ended:     r.Ended,
	}
}
