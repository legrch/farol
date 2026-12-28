package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const maxMessage = 8192

// CreateCommand carries the caller's own OperationID: a repeat with the same one
// is the same request.
type CreateCommand struct {
	Caller                                            capability.HandoffCaller
	OperationID, ProjectID, ExpectedRevision, Message string
	// DeadlineMillis is until when its caller waits, in Unix milliseconds. The run
	// bounds the whole call by it.
	DeadlineMillis string
}

// CreateResult names a dispatch only when Codex answered with its turn.
type CreateResult struct {
	TaskID, DispatchID string
	Accepted           bool
	Receipt            task.Receipt
}

// Create starts one worker per OperationID, however often and from however many
// calls or engine runs it is asked. An error other than task.ErrUnknown or
// capability.ErrHandoffHeld says that this call stored nothing.
func (s *Service) Create(ctx context.Context, c CreateCommand) (*CreateResult, error) {
	effect := capability.HandoffEffect{Action: task.Create, OperationID: c.OperationID, TaskID: s.taskID(c.OperationID), Message: c.Message, Selection: task.Selection{ProjectID: c.ProjectID}}
	receipt, err := s.change(ctx, c.Caller, effect, func(ctx context.Context, grant *capability.HandoffGrant, effect *capability.HandoffEffect) (capability.HandoffScope, error) {
		return s.create(ctx, grant, effect, c.ExpectedRevision)
	})
	if err != nil {
		return nil, err
	}
	out := &CreateResult{TaskID: effect.TaskID, Accepted: true, Receipt: receipt}
	if receipt.State == task.Known {
		out.DispatchID = c.OperationID
	}
	return out, nil
}

// admission checks one kind of change against the task and the folder as they are
// now, behind the turnstile, and completes the effect. A refusal stores nothing
// of the change.
type admission func(context.Context, *capability.HandoffGrant, *capability.HandoffEffect) (capability.HandoffScope, error)

// change stores and sends an effect once per operation ID. A stored one, also of
// an earlier run, only answers. The errors are those of Create.
func (s *Service) change(ctx context.Context, caller capability.HandoffCaller, effect capability.HandoffEffect, admit admission) (none task.Receipt, err error) {
	if !task.ID(effect.OperationID) || effect.Action != task.Create && !task.ID(effect.DispatchID) ||
		effect.Action != task.Cancel && (!task.Text(effect.Message, maxMessage) || strings.TrimSpace(effect.Message) == "") {
		return none, task.ErrInvalid
	}
	if caller == nil {
		return none, task.ErrUnavailable
	}
	if err := caller(ctx); err != nil {
		return none, err
	}
	// The journal is asked before the grant: a stored change is never told as one
	// that was not, whatever became of the grant since.
	release, err := s.d.Lifetime.Claim(effect.OperationID, caller)
	if err != nil {
		return none, err
	}
	defer release()
	stored, err := s.d.Journal.Lookup(ctx, effect.OperationID)
	if err != nil {
		return none, task.ErrUnknown // An unreadable journal is never an empty one.
	}
	var receipt task.Receipt
	var grant *capability.HandoffGrant
	if stored != nil {
		if grant, err = s.granted(ctx); err != nil {
			return none, task.ErrUnknown
		}
		receipt, err = s.replay(ctx, grant, stored, effect)
	} else {
		receipt, grant, err = s.launch(ctx, caller, effect, admit)
	}
	if err != nil {
		return none, err
	}
	// The intent is stored, so a withheld answer must not read as a refusal.
	if s.disclose(ctx, caller, grant) != nil {
		return none, task.ErrUnknown
	}
	return receipt, nil
}

// taskID is derived, so that a repeat in another run names the same task.
func (s *Service) taskID(operationID string) string {
	sum := sha256.Sum256([]byte("farol task handoff\x00" + s.d.Origin.ProfileID + "\x00" + operationID))
	return "t-" + hex.EncodeToString(sum[:12])
}

// replay answers a stored operation over the reading client, which cannot send it
// again. An operation the grant does not show is neither run nor described.
func (s *Service) replay(ctx context.Context, grant *capability.HandoffGrant, stored *repo.Operation, effect capability.HandoffEffect) (receipt task.Receipt, err error) {
	i := stored.Intent
	if !grant.Control || !s.visible(grant, i.Binding, i.Parent, i.Admission) {
		return task.Receipt{}, task.ErrUnknown
	}
	if i.Action != effect.Action || i.TaskID != effect.TaskID || i.Action == task.Create && i.Binding.ProjectID != effect.Selection.ProjectID {
		return task.Receipt{}, task.ErrConflict
	}
	effect.Selection, effect.Expected = selected(i.Binding), i.Expected
	err = s.d.Lifetime.Read(ctx, scope(grant, i.Admission), func(ctx context.Context, turn capability.HandoffTurn, _ repo.SelectedJournal) error {
		receipt, err = turn.Apply(context.WithoutCancel(ctx), effect)
		return err
	})
	if err != nil && !errors.Is(err, task.ErrConflict) {
		// It is stored and may run. Why it cannot be told now is no refusal of it.
		return task.Receipt{}, task.ErrUnknown
	}
	return receipt, err
}

// launch checks and stores behind the turnstile, so what was checked still holds
// when the intent is stored. The grant is read again after the wait, and it is the
// one the answer is told under.
func (s *Service) launch(ctx context.Context, caller capability.HandoffCaller, effect capability.HandoffEffect, admit admission) (none task.Receipt, grant *capability.HandoffGrant, err error) {
	release, err := s.d.Lifetime.Hold(ctx)
	if err != nil {
		return none, nil, err
	}
	defer release()
	grant, err = s.enter(ctx, caller)
	if err != nil {
		return none, nil, err
	}
	if !grant.Control {
		return none, nil, task.ErrUnsupported
	}
	turn, err := admit(ctx, grant, &effect)
	if err != nil {
		return none, nil, err
	}
	receipt, err := s.d.Lifetime.Dispatch(ctx, turn, effect)
	return receipt, grant, err
}

// create admits a new task in the granted folder at the revision the caller saw.
func (s *Service) create(ctx context.Context, grant *capability.HandoffGrant, effect *capability.HandoffEffect, revision string) (none capability.HandoffScope, err error) {
	binding := grant.Selection.Binding()
	if effect.Selection.ProjectID != binding.ProjectID {
		return none, task.ErrNotFound
	}
	if !grant.Capabilities.Create {
		return none, task.ErrUnsupported
	}
	if err := s.idle(ctx, grant); err != nil {
		return none, err
	}
	// True for this moment only: nothing keeps the folder at the revision.
	if head, err := s.d.Revisions.Head(ctx, binding.Writer); err != nil {
		return none, task.ErrUnavailable
	} else if head != revision {
		return none, ErrRevision
	}
	admission := task.AdmissionBinding{OwnerID: s.d.Origin.OwnerID, TaskID: effect.TaskID, TaskEpoch: 1}
	for _, minted := range []*string{&admission.SessionID, &admission.ParticipantID, &admission.TurnID} {
		if *minted, err = s.d.IDs.New(); err != nil {
			return none, task.ErrUnavailable
		}
	}
	effect.Selection = selected(binding)
	return scope(grant, admission), nil
}

// idle refuses while any task writes to the granted folder, or may. It counts
// tasks the grant does not show, of a Chat or another policy, too: two workers
// in one folder are worse than telling that there is one. Nothing else is told.
// The journal asks again when it stores the intent, for a Chat does not wait here.
func (s *Service) idle(ctx context.Context, grant *capability.HandoffGrant) error {
	stored, err := s.d.Journal.List(ctx)
	if err != nil {
		return task.ErrUnknown
	}
	folder := grant.Selection.Binding().Writer
	for _, found := range stored {
		t := found.Snapshot.Task
		if !t.Occupies(folder, found.Snapshot.Pending) {
			continue
		}
		if !s.visible(grant, t.Binding, t.Parent, t.Admission.Binding) {
			return task.ErrBusy
		}
		// It may have ended since anybody looked.
		if now, _, err := s.refresh(ctx, grant, &found.Snapshot); err != nil || now.Task.Occupies(folder, now.Pending) {
			return task.ErrBusy
		}
	}
	return nil
}

func selected(b task.Binding) task.Selection {
	return task.Selection{Provider: b.Provider, ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, ModelAlias: b.ModelAlias, Effort: b.Effort}
}
