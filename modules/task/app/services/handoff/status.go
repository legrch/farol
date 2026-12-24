package handoff

import (
	"context"

	"github.com/legrch/farol/modules/task/app/ports/capability"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/domain/task"
)

type StatusQuery struct {
	Caller capability.HandoffCaller
	TaskID string
}

// StatusResult has the actions the task takes now. A turn that MayNeedApproval
// can wait for the owner in Codex, which nothing here can see.
type StatusResult struct {
	Row             Row
	Reference       task.Reference
	Capabilities    task.Capabilities
	MayNeedApproval bool
}

// Status observes a running turn. When it cannot, the state is unknown and not
// the one stored last.
func (s *Service) Status(ctx context.Context, q StatusQuery) (*StatusResult, error) {
	grant, err := s.enter(ctx, q.Caller)
	if err != nil {
		return nil, err
	}
	found, err := s.latest(ctx, grant, q.TaskID)
	if err != nil {
		return nil, err
	}
	stored := repo.ProfileTask{Snapshot: *found}
	if found.Pending != "" {
		op, err := s.operation(ctx, grant, found.Pending)
		if err != nil {
			return nil, task.ErrUnknown
		}
		stored.Pending = op.Intent.Action
	}
	out := &StatusResult{Row: row(stored), Reference: found.Task.Reference, Capabilities: s.now(ctx, grant, found),
		MayNeedApproval: found.Task.Lifecycle == task.Running && grant.ApprovalPolicy != "never"}
	if err := s.disclose(ctx, q.Caller, grant); err != nil {
		return nil, err
	}
	return out, nil
}

// now is what the granted actions come to for a task as it stands: none while an
// outcome is unknown, and no message after a restart, which restores no admission.
func (s *Service) now(ctx context.Context, grant *capability.HandoffGrant, found *repo.Snapshot) task.Capabilities {
	live, fenced := s.d.Lifetime.Standing(ctx, scope(grant, found.Task.Admission.Binding).Turn)
	if found.Pending != "" || fenced {
		return task.Capabilities{}
	}
	granted := controls(grant)
	return task.Capabilities{Continue: found.Task.Allows(task.Continue, granted), Message: live && found.Task.Allows(task.Message, granted), Cancel: found.Task.Allows(task.Cancel, granted)}
}

type ResultQuery struct {
	Caller             capability.HandoffCaller
	TaskID, DispatchID string
}

// ResultResult is of one dispatch, also after a later one. Text is final only
// when Retained.
type ResultResult struct {
	TaskID, DispatchID string
	Lifecycle          task.Lifecycle
	Retained           bool
	Text               string
}

func (s *Service) Result(ctx context.Context, q ResultQuery) (*ResultResult, error) {
	grant, err := s.enter(ctx, q.Caller)
	if err != nil {
		return nil, err
	}
	if _, err := s.latest(ctx, grant, q.TaskID); err != nil {
		return nil, err
	}
	op, err := s.operation(ctx, grant, q.DispatchID)
	if err != nil {
		return nil, err
	}
	if op.Intent.TaskID != q.TaskID || op.Intent.Action != task.Create && op.Intent.Action != task.Continue {
		return nil, task.ErrNotFound
	}
	if !op.Settled {
		return nil, task.ErrUnknown
	}
	out := &ResultResult{TaskID: q.TaskID, DispatchID: q.DispatchID, Lifecycle: op.Receipt.Lifecycle, Retained: op.Receipt.Lifecycle.Terminal(), Text: op.Receipt.Result}
	if op.Receipt.State == task.Rejected {
		out.Lifecycle = task.Refused
	}
	if err := s.disclose(ctx, q.Caller, grant); err != nil {
		return nil, err
	}
	return out, nil
}

type OperationQuery struct {
	Caller      capability.HandoffCaller
	OperationID string
}

// OperationResult is always Accepted: an operation that is not in the journal
// answers task.ErrNotFound.
type OperationResult struct {
	OperationID, TaskID string
	Action              task.Action
	Accepted            bool
	Receipt             task.Receipt
}

// Operation is how a caller learns what became of an answer it never got.
func (s *Service) Operation(ctx context.Context, q OperationQuery) (*OperationResult, error) {
	grant, err := s.enter(ctx, q.Caller)
	if err != nil {
		return nil, err
	}
	op, err := s.operation(ctx, grant, q.OperationID)
	if err != nil {
		return nil, err
	}
	out := &OperationResult{OperationID: op.Intent.OperationID, TaskID: op.Intent.TaskID, Action: op.Intent.Action, Accepted: true, Receipt: op.Receipt}
	if !op.Settled {
		out.Receipt = task.Receipt{State: task.Uncertain}
	}
	if err := s.disclose(ctx, q.Caller, grant); err != nil {
		return nil, err
	}
	return out, nil
}
