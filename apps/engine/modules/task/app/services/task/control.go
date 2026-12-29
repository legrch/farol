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

// ResumeExactCommand is independent of ContinueExactCommand and legacy callers.
// The trusted Root supplies the selected Claude invocation and admission route.
type ResumeExactCommand struct {
	OperationID, TaskID, Message, ExpectedDispatchID string
}

// ResumeExactResult is the receipt of one admitted ResumeExact operation.
type ResumeExactResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}

// ResumeExact guards the selected terminal dispatch in the existing snapshot
// and journal CAS. It resumes through task.Resume, never through ContinueExact.
func (s *Service) ResumeExact(ctx context.Context, req ResumeExactCommand) (*ResumeExactResult, error) {
	if !task.ID(req.ExpectedDispatchID) {
		return nil, task.ErrInvalid
	}
	out, err := s.control(ctx, mutationCommand{OperationID: req.OperationID, TaskID: req.TaskID, Message: req.Message, Action: task.Resume}, req.ExpectedDispatchID)
	if err != nil {
		return nil, err
	}
	return (*ResumeExactResult)(out), nil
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
