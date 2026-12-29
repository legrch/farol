package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type OperationQuery struct{ OperationID string }

type OperationResult struct {
	OperationID, TaskID string
	Action              task.Action
	Lineage             task.Reference
	Receipt             task.Receipt
}

// Operation is a read-only reconnect query. It never replays a mutation or calls a provider.
func (s *Service) Operation(ctx context.Context, req OperationQuery) (*OperationResult, error) {
	if !task.ID(req.OperationID) {
		return nil, task.ErrInvalid
	}
	op, err := s.journal.Lookup(ctx, req.OperationID)
	if err != nil {
		return nil, task.ErrUnknown
	}
	if op == nil {
		return nil, task.ErrNotFound
	}
	if err := s.recheck(ctx, op.Intent.Binding); err != nil {
		return nil, err
	}
	if op.Intent.Action == task.Deliver {
		if err := s.authority.RecheckParent(ctx, op.Intent.Parent); err != nil {
			return nil, err
		}
	}
	receipt := op.Receipt
	if !op.Settled {
		receipt = task.Receipt{State: task.Uncertain}
	}
	return &OperationResult{op.Intent.OperationID, op.Intent.TaskID, op.Intent.Action, op.Lineage, receipt}, nil
}
