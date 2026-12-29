package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// DeliverExact admits the same terminal snapshot checked against both target
// identities. It never substitutes a newer dispatch after a separate read.
func (s *Service) DeliverExact(ctx context.Context, req DeliverExactCommand) (*DeliverExactResult, error) {
	if !exactTargetValid(req.ExpectedDispatchID, req.ExpectedReference) {
		return nil, task.ErrInvalid
	}
	out, err := s.deliver(ctx, DeliverCommand{req.OperationID, req.TaskID}, req.ExpectedDispatchID, &req.ExpectedReference)
	if err != nil {
		return nil, err
	}
	return (*DeliverExactResult)(out), nil
}

type DeliverExactCommand struct {
	OperationID, TaskID, ExpectedDispatchID string
	ExpectedReference                       task.Reference
}

// DeliverExactResult is the receipt of one admitted DeliverExact operation.
type DeliverExactResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}
