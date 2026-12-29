package delegation

import (
	"context"

	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var continuing = invocation.Call[wire.TaskRoutedContinue, *taskv1.DelegationMutation]{
	Request: "TaskRoutedContinue", Response: "TaskMutation", Ended: ended[wire.TaskRoutedContinue], Status: certain,
}

// Continue starts the next dispatch of the task.
func (s *Server) Continue(ctx context.Context, in *taskv1.DelegationRoutedFollow) (*taskv1.DelegationMutation, error) {
	turn, ctx, cancel, err := s.turns.effect(ctx, in.GetHandleId(), in.GetDeadlineMillis())
	if err != nil {
		return nil, err
	}
	defer cancel()
	made, err := turn.Continue(ctx, invocation.Operation(ctx), ContinueRequest{DispatchID: in.GetRequest().GetDispatchId(), Message: in.GetRequest().GetMessage()})
	if err != nil {
		return nil, err
	}
	return mutation(made), nil
}

func (g *Ingress) Continue(ctx context.Context, operationID string, req ContinueRequest) (*controlct.MutationResponse, error) {
	return enter(ctx, g, selectedTurn, func() (*controlct.MutationResponse, error) {
		return g.control.ContinueExact(ctx, controlct.ContinueExactRequest{OperationID: operationID, TaskID: g.scope.TaskID, Message: req.Message, ExpectedDispatchID: req.DispatchID})
	})
}
