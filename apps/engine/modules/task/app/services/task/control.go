package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ControlCommand selects Continue, Resume, Message or Cancel for a Task
// through its legacy, unguarded target.
type ControlCommand struct {
	OperationID, TaskID, Message string
	Action                       task.Action
}

// ControlResult is the receipt of one admitted Control operation.
type ControlResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}

// Control distinguishes active Message/Cancel from terminal Continue/Resume.
func (s *Service) Control(ctx context.Context, req ControlCommand) (*ControlResult, error) {
	out, err := s.control(ctx, mutationCommand(req), "")
	if err != nil {
		return nil, err
	}
	return (*ControlResult)(out), nil
}

func (s *Service) control(ctx context.Context, req mutationCommand, expectedDispatchID string) (*mutationResult, error) {
	return s.controlTarget(ctx, req, expectedDispatchID, nil, "")
}

func (s *Service) controlTarget(ctx context.Context, req mutationCommand, expectedDispatchID string, expectedReference *task.Reference, replaces string) (*mutationResult, error) {
	if !validRequest(req) || (req.Action != task.Continue && req.Action != task.Resume && req.Action != task.Message && req.Action != task.Cancel) {
		return nil, task.ErrInvalid
	}
	if replay, found, err := s.replayWithTarget(ctx, req, nil, nil, expectedDispatchID, expectedReference); found {
		return replay, err
	}
	before, err := s.journal.Read(ctx, req.TaskID)
	if err != nil {
		return nil, classifiedRead(err)
	}
	if before == nil {
		return nil, task.ErrNotFound
	}
	if expectedDispatchID != "" && before.Task.DispatchID != expectedDispatchID {
		return nil, task.ErrIdentity
	}
	if expectedReference != nil && before.Task.Reference != *expectedReference {
		return nil, task.ErrIdentity
	}
	if before.Pending != replaces {
		return nil, task.ErrUnknown
	}
	if err := s.admissible(ctx, req.Action, before.Task.Binding, before.Task.Parent); err != nil {
		return nil, err
	}
	provider := s.providers[before.Task.Binding.Provider]
	if provider == nil {
		return nil, task.ErrUnavailable
	}
	caps, err := provider.Supports(ctx, before.Task.Binding)
	if err != nil {
		return nil, err
	}
	if !caps.Supports(req.Action) {
		return nil, task.ErrUnsupported
	}
	if !before.Task.Allows(req.Action, caps) {
		return nil, task.ErrState
	}
	intent := task.Intent{OperationID: req.OperationID, TaskID: req.TaskID, Action: req.Action, Binding: before.Task.Binding, Parent: before.Task.Parent, Expected: before.Task.Reference}
	if expectedReference != nil {
		intent.ExactDispatchID = expectedDispatchID
	}
	return s.executeWithDispatch(ctx, req, intent, *before, expectedDispatchID)
}
