package delegation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var resuming = invocation.Call[wire.TaskRoutedResume, *taskv1.DelegationMutation]{
	Request: "TaskRoutedResume", Response: "TaskMutation", Ended: ended[wire.TaskRoutedResume], Status: certain,
}

// Resume takes up an ended Claude dispatch again.
func (s *Server) Resume(ctx context.Context, in *taskv1.DelegationRoutedFollow) (*taskv1.DelegationMutation, error) {
	turn, ctx, cancel, err := s.turns.effect(ctx, in.GetHandleId(), in.GetDeadlineMillis())
	if err != nil {
		return nil, err
	}
	defer cancel()
	made, err := turn.Resume(ctx, invocation.Operation(ctx), ResumeRequest{DispatchID: in.GetRequest().GetDispatchId(), Message: in.GetRequest().GetMessage()})
	if err != nil {
		return nil, err
	}
	return mutation(made), nil
}
