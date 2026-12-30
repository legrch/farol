package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type ResultQuery struct{ TaskID string }

type ResultResult struct {
	TaskID, DispatchID string
	Reference          task.Reference
	Lifecycle          task.Lifecycle
	Text               string
	Retained           bool
}

func (s *Service) Result(ctx context.Context, req ResultQuery) (*ResultResult, error) {
	status, err := s.Status(ctx, StatusQuery{req.TaskID})
	if err != nil {
		return nil, err
	}
	current := status.Task.Run
	if status.PendingOperationID != "" {
		return nil, task.ErrUnknown
	}
	return &ResultResult{status.Task.ID, current.DispatchID, current.Reference, current.Lifecycle, current.Result, current.Lifecycle.Terminal()}, nil
}
