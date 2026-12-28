package delegation

import (
	"context"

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
