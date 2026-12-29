package delegation

import (
	"context"

	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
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

// Resume selects the exact terminal Claude dispatch. The Task owner guards
// that parent in the same journal CAS; the body cannot choose a provider session.
func (g *Ingress) Resume(ctx context.Context, operationID string, req ResumeRequest) (*controlct.MutationResponse, error) {
	return enter(ctx, g, selectedTurn, func() (*controlct.MutationResponse, error) {
		return g.control.ResumeExact(ctx, controlct.ResumeExactRequest{OperationID: operationID, TaskID: g.scope.TaskID, Message: req.Message, ExpectedDispatchID: req.DispatchID})
	})
}
