package handoff

import (
	"context"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var creating = invocation.Call[wire.TaskHandoffCreate, *taskv1.HandoffMutation]{
	Response: "TaskHandoffMutation",
	Ended:    ended[wire.TaskHandoffCreate],
	Status:   certain[*taskv1.HandoffMutation],
}

// Create starts a task.
func (s *Server) Create(ctx context.Context, in *taskv1.HandoffCreate) (*taskv1.HandoffMutation, error) {
	made, err := s.tasks.CreateHandoff(budgetcap.Ending(ctx, invocation.Ending(ctx)), handoffsvc.CreateHandoffCommand{
		OperationID:      invocation.Operation(ctx),
		DeadlineMillis:   in.GetDeadlineMillis(),
		ProjectID:        in.GetProjectId(),
		ExpectedRevision: in.GetExpectedRevision(),
		Message:          in.GetMessage(),
	})
	if err != nil {
		return nil, err
	}
	return mutation(made.TaskID, made.DispatchID, made.Accepted, made.Receipt), nil
}
