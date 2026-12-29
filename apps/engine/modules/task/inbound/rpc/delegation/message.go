package delegation

import (
	"context"

	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var steering = invocation.Call[wire.TaskRoutedMessage, *taskv1.DelegationMutation]{
	Request: "TaskRoutedMessage", Response: "TaskMutation", Ended: ended[wire.TaskRoutedMessage], Status: certain,
}

// Message steers the dispatch at work.
func (s *Server) Message(ctx context.Context, in *taskv1.DelegationRoutedFollow) (*taskv1.DelegationMutation, error) {
	turn, ctx, cancel, err := s.turns.effect(ctx, in.GetHandleId(), in.GetDeadlineMillis())
	if err != nil {
		return nil, err
	}
	defer cancel()
	made, err := turn.Message(ctx, invocation.Operation(ctx), MessageRequest{DispatchID: in.GetRequest().GetDispatchId(), Message: in.GetRequest().GetMessage()})
	if err != nil {
		return nil, err
	}
	return mutation(made), nil
}

// Message targets this selected active dispatch through the original owner.
// The service owns replay/UNKNOWN fences; no read refreshes admission here.
func (g *Ingress) Message(ctx context.Context, operationID string, req MessageRequest) (*controlct.MutationResponse, error) {
	return enter(ctx, g, selectedTurn, func() (*controlct.MutationResponse, error) {
		return g.control.MessageExact(ctx, controlct.MessageExactRequest{OperationID: operationID, TaskID: g.scope.TaskID, Message: req.Message, ExpectedDispatchID: req.DispatchID})
	})
}
