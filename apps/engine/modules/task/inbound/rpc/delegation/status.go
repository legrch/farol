package delegation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var looking = invocation.Call[wire.TaskRoutedDispatchRequest, *taskv1.DelegationDispatch]{
	Request: "TaskRoutedDispatchRequest", Response: "TaskDispatch", Ended: ended[wire.TaskRoutedDispatchRequest],
}

// Status answers what the journal holds of a dispatch, without its text.
func (s *Server) Status(ctx context.Context, in *taskv1.DelegationRoutedDispatch) (*taskv1.DelegationDispatch, error) {
	turn, err := s.turns.turn(ctx, in.GetHandleId())
	if err != nil {
		return nil, err
	}
	found, err := turn.Status(ctx, DispatchRequest{DispatchID: in.GetRequest().GetDispatchId()})
	if err != nil {
		return nil, err
	}
	return dispatched(found), nil
}

func (g *Ingress) Status(ctx context.Context, req DispatchRequest) (*DispatchResponse, error) {
	return g.dispatch(ctx, req, false)
}
