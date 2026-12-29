package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (s *Service) MessageExact(ctx context.Context, req MessageExactCommand) (*MessageExactResult, error) {
	if !task.ID(req.ExpectedDispatchID) {
		return nil, task.ErrInvalid
	}
	out, err := s.control(ctx, mutationCommand{OperationID: req.OperationID, TaskID: req.TaskID, Message: req.Message, Action: task.Message}, req.ExpectedDispatchID)
	if err != nil {
		return nil, err
	}
	return (*MessageExactResult)(out), nil
}

// MessageExactCommand selects the existing active dispatch, not a new turn.
// The owner captures its provider reference in the same snapshot/journal CAS.
type MessageExactCommand struct {
	OperationID, TaskID, Message, ExpectedDispatchID string
}

// MessageExactResult is the receipt of one admitted MessageExact operation.
type MessageExactResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}
