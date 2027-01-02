package handoff

import (
	"context"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var recalling = invocation.Call[wire.TaskHandoffOperationRequest, *taskv1.HandoffOperation]{
	Response: "TaskHandoffOperation",
	Ended:    ended[wire.TaskHandoffOperationRequest],
}

// Operation answers what became of an operation. It is a read, which ran whatever
// the receipt says.
func (s *Server) Operation(ctx context.Context, in *taskv1.HandoffOperationRequest) (*taskv1.HandoffOperation, error) {
	found, err := s.tasks.ReadOperation(budgetcap.Ending(ctx, invocation.Ending(ctx)), handoffsvc.ReadOperationQuery{OperationID: in.GetOperationId()})
	if err != nil {
		return nil, err
	}
	return stored(found), nil
}

func stored(r *handoffsvc.ReadOperationResult) *taskv1.HandoffOperation {
	return &taskv1.HandoffOperation{
		OperationId: r.OperationID,
		Action:      string(r.Action),
		TaskId:      r.TaskID,
		Accepted:    r.Accepted,
		Receipt:     receipt(r.Receipt),
	}
}
