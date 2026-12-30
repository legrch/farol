package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type CreateCommand struct {
	OperationID, TaskID, Message string
	Selection                    task.Selection
	Parent                       task.Parent
}

type CreateResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}

func (s *Service) Create(ctx context.Context, req CreateCommand) (*CreateResult, error) {
	mutation := mutationCommand{req.OperationID, req.TaskID, req.Message, task.Create}
	if !validRequest(mutation) || !req.Parent.Valid() {
		return nil, task.ErrInvalid
	}
	if req.Parent.ThreadID != "" {
		if err := s.authority.RecheckParent(ctx, req.Parent); err != nil {
			return nil, err
		}
	}
	// Replay uses the retained selection, never newly interpreted settings.
	if op, err := s.journal.Lookup(ctx, req.OperationID); err != nil {
		return nil, task.ErrUnknown
	} else if op != nil {
		if !op.Intent.Binding.Matches(req.Selection) {
			return nil, task.ErrConflict
		}
		replay, _, err := s.replay(ctx, mutation, nil, &req.Parent)
		if err != nil {
			return nil, err
		}
		return &CreateResult{replay.OperationID, replay.TaskID, replay.Receipt}, nil
	}
	resolved, err := s.Resolve(ctx, ResolveQuery{req.Selection})
	if err != nil {
		return nil, err
	}
	if !resolved.Capabilities.Create {
		return nil, task.ErrUnsupported
	}
	initial, err := task.New(req.TaskID, resolved.Binding, req.Parent)
	if err != nil {
		return nil, err
	}
	before := repo.Snapshot{Task: initial}
	intent := task.Intent{OperationID: req.OperationID, TaskID: req.TaskID, Action: task.Create, Binding: resolved.Binding, Parent: req.Parent}
	result, err := s.execute(ctx, mutation, intent, before)
	if err != nil {
		return nil, err
	}
	return &CreateResult{result.OperationID, result.TaskID, result.Receipt}, nil
}

func (s *Service) execute(ctx context.Context, req mutationCommand, intent task.Intent, before repo.Snapshot) (*mutationResult, error) {
	return s.executeWithDispatch(ctx, req, intent, before, "")
}
