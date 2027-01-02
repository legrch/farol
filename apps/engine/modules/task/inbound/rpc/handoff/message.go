package handoff

import (
	"context"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var steering = following()

// Message steers the turn at work.
func (s *Server) Message(ctx context.Context, in *taskv1.HandoffFollow) (*taskv1.HandoffMutation, error) {
	sent, err := s.tasks.SendMessage(budgetcap.Ending(ctx, invocation.Ending(ctx)), follow(ctx, in))
	if err != nil {
		return nil, err
	}
	return mutation(sent.TaskID, sent.DispatchID, sent.Accepted, sent.Receipt), nil
}

// following is a method on the wire that goes on with a task.
func following() invocation.Call[wire.TaskHandoffFollow, *taskv1.HandoffMutation] {
	return invocation.Call[wire.TaskHandoffFollow, *taskv1.HandoffMutation]{
		Response: "TaskHandoffMutation",
		Ended:    ended[wire.TaskHandoffFollow],
		Status:   certain[*taskv1.HandoffMutation],
	}
}

func follow(ctx context.Context, in *taskv1.HandoffFollow) handoffsvc.SendMessageCommand {
	return handoffsvc.SendMessageCommand{
		OperationID:    invocation.Operation(ctx),
		DeadlineMillis: in.GetDeadlineMillis(),
		TaskID:         in.GetTaskId(),
		DispatchID:     in.GetDispatchId(),
		Message:        in.GetMessage(),
	}
}
