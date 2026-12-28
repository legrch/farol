package delegation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var resolving = invocation.Call[wire.TaskRoutedRequest, *taskv1.DelegationResolution]{
	Request: "TaskRoutedRequest", Response: "TaskResolution", Ended: ended[wire.TaskRoutedRequest],
}

// Resolve answers what the turn is bound to.
func (s *Server) Resolve(ctx context.Context, in *taskv1.DelegationRouted) (*taskv1.DelegationResolution, error) {
	turn, err := s.turns.turn(ctx, in.GetHandleId())
	if err != nil {
		return nil, err
	}
	found, err := turn.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	return resolution(found), nil
}
