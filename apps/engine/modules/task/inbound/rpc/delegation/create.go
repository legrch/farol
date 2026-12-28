package delegation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var creating = invocation.Call[wire.TaskRoutedCreate, *taskv1.DelegationMutation]{
	Request: "TaskRoutedCreate", Response: "TaskMutation", Ended: ended[wire.TaskRoutedCreate], Status: certain,
}

// Create starts the task.
func (s *Server) Create(ctx context.Context, in *taskv1.DelegationRoutedCreate) (*taskv1.DelegationMutation, error) {
	turn, ctx, cancel, err := s.turns.effect(ctx, in.GetHandleId(), in.GetDeadlineMillis())
	if err != nil {
		return nil, err
	}
	defer cancel()
	made, err := turn.Create(ctx, invocation.Operation(ctx), CreateRequest{Message: in.GetRequest().GetMessage()})
	if err != nil {
		return nil, err
	}
	return mutation(made), nil
}
