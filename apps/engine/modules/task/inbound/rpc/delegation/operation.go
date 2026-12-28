package delegation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var recalling = invocation.Call[wire.TaskRoutedOperationRequest, *taskv1.DelegationOperation]{
	Request: "TaskRoutedOperationRequest", Response: "TaskOperation", Ended: ended[wire.TaskRoutedOperationRequest],
}

// Operation answers what became of an operation, by its ID.
func (s *Server) Operation(ctx context.Context, in *taskv1.DelegationRoutedOperation) (*taskv1.DelegationOperation, error) {
	turn, err := s.turns.turn(ctx, in.GetHandleId())
	if err != nil {
		return nil, err
	}
	found, err := turn.Operation(ctx, OperationRequest{OperationID: in.GetRequest().GetOperationId()})
	if err != nil {
		return nil, err
	}
	return operation(found), nil
}
