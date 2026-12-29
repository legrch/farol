package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ContinueExactCommand opts into dispatch-scoped completed-parent control.
// ControlCommand remains unchanged for existing positional and legacy callers.
type ContinueExactCommand struct {
	OperationID, TaskID, Message, ExpectedDispatchID string
}

// ContinueExactResult is the receipt of one admitted ContinueExact operation.
type ContinueExactResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}

// ContinueExact binds the requested parent dispatch to the same snapshot whose
// revision is admitted by the existing journal CAS. It never substitutes latest
// state after an independent parent read, and never selects a new admission epoch.
func (s *Service) ContinueExact(ctx context.Context, req ContinueExactCommand) (*ContinueExactResult, error) {
	if !task.ID(req.ExpectedDispatchID) {
		return nil, task.ErrInvalid
	}
	out, err := s.control(ctx, mutationCommand{OperationID: req.OperationID, TaskID: req.TaskID, Message: req.Message, Action: task.Continue}, req.ExpectedDispatchID)
	if err != nil {
		return nil, err
	}
	return (*ContinueExactResult)(out), nil
}
