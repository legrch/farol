package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// CancelExactCommand binds cancellation to the original dispatch and complete
// provider reference. It cannot select authority or a new admission epoch.
type CancelExactCommand struct {
	OperationID, TaskID, ExpectedDispatchID string
	ExpectedReference                       task.Reference
	// Replaces names the message or stop of unknown outcome that this one takes the
	// place of. It is never known once this one is stored, and pending until then.
	Replaces string
}

// CancelExactResult is the receipt of one admitted CancelExact operation.
type CancelExactResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}

func (s *Service) CancelExact(ctx context.Context, req CancelExactCommand) (*CancelExactResult, error) {
	if !exactTargetValid(req.ExpectedDispatchID, req.ExpectedReference) {
		return nil, task.ErrInvalid
	}
	out, err := s.controlTarget(ctx, mutationCommand{OperationID: req.OperationID, TaskID: req.TaskID, Action: task.Cancel}, req.ExpectedDispatchID, &req.ExpectedReference, req.Replaces)
	if err != nil {
		return nil, err
	}
	return (*CancelExactResult)(out), nil
}
