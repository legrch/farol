package delegation

import (
	"context"

	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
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

func (g *Ingress) Create(ctx context.Context, operationID string, req CreateRequest) (*controlct.MutationResponse, error) {
	return enter(ctx, g, selectedTurn, func() (*controlct.MutationResponse, error) {
		return g.control.Create(ctx, controlct.CreateRequest{OperationID: operationID, TaskID: g.scope.TaskID, Message: req.Message, Selection: g.selection, Parent: g.parent})
	})
}
