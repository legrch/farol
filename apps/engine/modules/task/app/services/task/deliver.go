package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type DeliverCommand struct{ OperationID, TaskID string }

type DeliverResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}

func (s *Service) Deliver(ctx context.Context, req DeliverCommand) (*DeliverResult, error) {
	return s.deliver(ctx, req, "", nil)
}
