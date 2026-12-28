package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ErrDispatch refuses a change of another turn than the task is at.
var ErrDispatch = errors.New("TASK_DISPATCH_CHANGED")

// MessageCommand names the turn the caller saw in DispatchID.
type MessageCommand struct {
	Caller                                   capability.HandoffCaller
	OperationID, TaskID, DispatchID, Message string
	// DeadlineMillis is until when its caller waits, in Unix milliseconds. The run
	// bounds the whole call by it.
	DeadlineMillis string
}

// MessageResult has the steered turn in DispatchID.
type MessageResult struct {
	TaskID, DispatchID string
	Accepted           bool
	Receipt            task.Receipt
}

// Message steers the running turn. Codex took it when the receipt is known, which
// does not say that the turn acts on it.
func (s *Service) Message(ctx context.Context, c MessageCommand) (*MessageResult, error) {
	receipt, err := s.change(ctx, c.Caller, capability.HandoffEffect{Action: task.Message, OperationID: c.OperationID, TaskID: c.TaskID, DispatchID: c.DispatchID, Message: c.Message}, s.follow)
	if err != nil {
		return nil, err
	}
	return &MessageResult{TaskID: c.TaskID, DispatchID: c.DispatchID, Accepted: true, Receipt: receipt}, nil
}

// ContinueCommand names the ended turn that the next one follows.
type ContinueCommand MessageCommand

// ContinueResult names the new dispatch only when Codex answered with its turn.
type ContinueResult MessageResult

// Continue starts the next turn of a task whose last one completed, failed or was
// interrupted, also one that was stopped.
func (s *Service) Continue(ctx context.Context, c ContinueCommand) (*ContinueResult, error) {
	receipt, err := s.change(ctx, c.Caller, capability.HandoffEffect{Action: task.Continue, OperationID: c.OperationID, TaskID: c.TaskID, DispatchID: c.DispatchID, Message: c.Message}, s.follow)
	if err != nil {
		return nil, err
	}
	out := &ContinueResult{TaskID: c.TaskID, Accepted: true, Receipt: receipt}
	if receipt.State == task.Known {
		out.DispatchID = c.OperationID
	}
	return out, nil
}

// follow admits a message or a continue. A continue takes the folder again, under
// the next epoch of the task's admission.
func (s *Service) follow(ctx context.Context, grant *capability.HandoffGrant, effect *capability.HandoffEffect) (none capability.HandoffScope, err error) {
	found, err := s.find(ctx, grant, effect.TaskID)
	if err != nil {
		return none, err
	}
	if found, _, err = s.refresh(ctx, grant, found); err != nil {
		return none, task.ErrUnavailable // Nothing of this change is stored.
	}
	if err := s.allowed(ctx, grant, found, effect); err != nil {
		return none, err
	}
	turn := scope(grant, found.Task.Admission.Binding)
	if effect.Action == task.Continue {
		if err := s.idle(ctx, grant); err != nil {
			return none, err
		}
		turn.Turn.TaskEpoch++
		if turn.Turn.TurnID, err = s.d.IDs.New(); err != nil {
			return none, task.ErrUnavailable
		}
	}
	return turn, nil
}

// allowed refuses what the status of the task does not offer.
func (s *Service) allowed(ctx context.Context, grant *capability.HandoffGrant, found *repo.Snapshot, effect *capability.HandoffEffect) error {
	if found.Task.DispatchID != "" && found.Task.DispatchID != effect.DispatchID {
		return ErrDispatch
	}
	if !controls(grant).Supports(effect.Action) {
		return task.ErrUnsupported
	}
	if !s.now(ctx, grant, found).Supports(effect.Action) {
		return task.ErrState
	}
	return nil
}
