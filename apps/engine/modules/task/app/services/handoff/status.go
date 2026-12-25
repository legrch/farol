package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type StatusQuery struct {
	Caller capability.HandoffCaller
	TaskID string
	// IncludeEvidence asks for what an ended turn reported too, which is a slow
	// read of Codex of its own.
	IncludeEvidence bool
}

// StatusResult has the actions the task takes now. Without Observed the row is
// what was stored last, and the turn may have ended since. A turn that
// MayNeedApproval can wait for the owner in Codex, which nothing here can see.
//
// Evidence is what Codex reported of the ended turn that Reference names; Farol
// has checked none of it. EvidenceState says what became of an asked read and is
// empty without one. Evidence is there only when it is EvidenceRead: none never
// means that the turn did nothing.
type StatusResult struct {
	Row             Row
	Reference       task.Reference
	Capabilities    task.Capabilities
	MayNeedApproval bool
	Observed        bool
	Evidence        *clientport.TurnEvidence
	EvidenceState   EvidenceState
}

// EvidenceState is what became of an asked read of evidence.
type EvidenceState string

const (
	EvidenceRead EvidenceState = "read"
	// The turn ended, and what it reported could not be read now: another read
	// runs, the call had too little time left, or Codex could not be read.
	EvidenceUnreadable EvidenceState = "unreadable"
	// Nothing was read, for no end of the turn is seen.
	EvidenceTurnNotSeenEnded EvidenceState = "turn_not_seen_ended"
)

// Status observes a running turn, or says that it did not.
func (s *Service) Status(ctx context.Context, q StatusQuery) (*StatusResult, error) {
	grant, err := s.enter(ctx, q.Caller)
	if err != nil {
		return nil, err
	}
	found, observed, err := s.latest(ctx, grant, q.TaskID)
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
	out := &StatusResult{Row: row(stored), Observed: observed, Reference: found.Task.Reference, Capabilities: s.now(ctx, grant, found),
		MayNeedApproval: found.Task.Lifecycle == task.Running && grant.ApprovalPolicy != "never"}
	if q.IncludeEvidence {
		out.EvidenceState = EvidenceTurnNotSeenEnded
		if observed && found.Pending == "" && found.Task.Lifecycle.Terminal() && found.Task.Reference.Complete(task.Codex) {
			// A turn whose work cannot be read is still a turn that ended.
			out.EvidenceState = EvidenceUnreadable
			if read, err := s.d.Lifetime.Evidence(ctx, scope(grant, found.Task.Admission.Binding), found.Task.Reference); err == nil {
				out.Evidence, out.EvidenceState = &read, EvidenceRead
			}
		}
	}
	if err := s.disclose(ctx, q.Caller, grant); err != nil {
		return nil, err
	}
	return out, nil
}

// now is what the granted actions come to for a task as it stands: only a stop
// while an outcome is unknown, no message after a restart or an unknown outcome,
// which both end the admission, and none for a task of a volume that was
// renumbered since: Codex is written to only under the binding the task was
// started with. A turn whose end was reported takes no stop, although Codex may
// still list it as running.
func (s *Service) now(ctx context.Context, grant *capability.HandoffGrant, found *repo.Snapshot) task.Capabilities {
	if found.Task.Binding != grant.Selection.Binding() {
		return task.Capabilities{}
	}
	granted, settled := controls(grant), found.Pending == ""
	return task.Capabilities{
		Continue: settled && found.Task.Allows(task.Continue, granted),
		Message:  settled && found.Task.Allows(task.Message, granted) && s.d.Lifetime.Standing(ctx, scope(grant, found.Task.Admission.Binding).Turn),
		Cancel:   found.Task.Allows(task.Cancel, granted) && !s.reported(ctx, found.Task.DispatchID),
	}
}

// reported says that the journal has the end of a turn, or cannot say that it has
// not.
func (s *Service) reported(ctx context.Context, dispatchID string) bool {
	op, err := s.d.Journal.Lookup(ctx, dispatchID)
	return err != nil || op != nil && op.Events.Reported().Terminal()
}

type ResultQuery struct {
	Caller             capability.HandoffCaller
	TaskID, DispatchID string
}

// ResultResult is of one dispatch, also after a later one. Text is final only
// when Retained, which a completed turn whose text could not be read is not.
// Observed is that of StatusResult.
type ResultResult struct {
	TaskID, DispatchID string
	Lifecycle          task.Lifecycle
	Retained, Observed bool
	Text               string
}

func (s *Service) Result(ctx context.Context, q ResultQuery) (*ResultResult, error) {
	grant, err := s.enter(ctx, q.Caller)
	if err != nil {
		return nil, err
	}
	_, observed, err := s.latest(ctx, grant, q.TaskID)
	if err != nil {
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
	out := &ResultResult{TaskID: q.TaskID, DispatchID: q.DispatchID, Lifecycle: op.Receipt.Lifecycle, Retained: op.Receipt.Lifecycle.Terminal(), Observed: observed || op.Receipt.Lifecycle.Terminal(), Text: op.Receipt.Result}
	// Codex always ends a completed turn with a text: none here was not read.
	if op.Receipt.Lifecycle == task.Completed && op.Receipt.Result == "" {
		out.Retained = false
	}
	if op.Receipt.State == task.Rejected {
		out.Lifecycle, out.Observed = task.Refused, true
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

// Operation is how a caller learns what became of an answer it never got. It asks
// no provider: a status is what settles an unknown outcome.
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
	if err := s.disclose(ctx, q.Caller, grant); err != nil {
		return nil, err
	}
	return out, nil
}
