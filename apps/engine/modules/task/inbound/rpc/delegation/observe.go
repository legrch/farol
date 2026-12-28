package delegation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.TaskRoutedRequest, *taskv1.DelegationStatus]{
	Request: "TaskRoutedRequest", Response: "TaskStatus", Ended: ended[wire.TaskRoutedRequest],
}

// Observe asks the provider where the task stands. It is a read: it cannot issue a
// new provider turn. The selected owner may retain what it saw, and an unknown
// never becomes a dispatch.
func (s *Server) Observe(ctx context.Context, in *taskv1.DelegationRouted) (*taskv1.DelegationStatus, error) {
	turn, err := s.turns.turn(ctx, in.GetHandleId())
	if err != nil {
		return nil, err
	}
	found, err := turn.Observe(ctx)
	if err != nil {
		return nil, err
	}
	return status(found), nil
}
