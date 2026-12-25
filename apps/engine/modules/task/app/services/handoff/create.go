package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	if !task.ID(c.OperationID) || !task.Text(c.Message, maxMessage) || strings.TrimSpace(c.Message) == "" {
		return nil, task.ErrInvalid
	}
	grant, err := s.control(ctx, c.Caller)
	if err != nil {
		return nil, err
	}
	release, err := s.d.Lifetime.Claim(c.OperationID, c.Caller)
	if err != nil {
		return nil, err
	}
	defer release()
	effect := capability.HandoffEffect{Action: task.Create, OperationID: c.OperationID, TaskID: s.taskID(c.OperationID), Message: c.Message}
	stored, err := s.d.Journal.Lookup(ctx, c.OperationID)
	if err != nil {
		return nil, task.ErrUnknown // An unreadable journal is never an empty one.
	}
	var receipt task.Receipt
	if stored != nil {
		receipt, err = s.replay(ctx, grant, stored, c.ProjectID, effect)
	} else {
		receipt, grant, err = s.launch(ctx, c, effect)
	}
	if err != nil {
		return nil, err
	}
	// The intent is stored, so a withheld answer must not read as a refusal.
	if s.disclose(ctx, c.Caller, grant) != nil {
		return nil, task.ErrUnknown
	}
	out := &CreateResult{TaskID: effect.TaskID, Accepted: true, Receipt: receipt}
	if receipt.State == task.Known {
		out.DispatchID = c.OperationID
	}
	return out, nil
}

// control is enter for a change.
func (s *Service) control(ctx context.Context, caller capability.HandoffCaller) (*capability.HandoffGrant, error) {
	grant, err := s.enter(ctx, caller)
	if err != nil {
		return nil, err
	}
	if !grant.Control {
		return nil, task.ErrUnsupported
	}
	return grant, nil
}

// taskID is derived, so that a repeat in another run names the same task.
func (s *Service) taskID(operationID string) string {
	sum := sha256.Sum256([]byte("farol task handoff\x00" + s.d.Origin.ProfileID + "\x00" + operationID))
	return "t-" + hex.EncodeToString(sum[:12])
}

// replay answers a stored create over the reading client, which cannot send it
// again. An operation the grant does not show is neither run nor described.
func (s *Service) replay(ctx context.Context, grant *capability.HandoffGrant, stored *repo.Operation, projectID string, effect capability.HandoffEffect) (receipt task.Receipt, err error) {
	i := stored.Intent
	if !s.visible(grant, i.Binding, i.Parent, i.Admission) {
		return task.Receipt{}, task.ErrUnknown
	}
	if i.Action != effect.Action || i.TaskID != effect.TaskID || i.Binding.ProjectID != projectID {
		return task.Receipt{}, task.ErrConflict
	}
	effect.Selection = selected(i.Binding)
	err = s.d.Lifetime.Read(ctx, scope(grant, i.Admission), func(ctx context.Context, turn capability.HandoffTurn, _ repo.SelectedJournal) error {
		receipt, err = turn.Apply(ctx, effect)
		return err
	})
	return receipt, err
}

// launch checks and stores behind the turnstile, so what was checked still holds
// when the intent is stored. The grant is read again after the wait, and it is the
// one the answer is told under.
func (s *Service) launch(ctx context.Context, c CreateCommand, effect capability.HandoffEffect) (none task.Receipt, grant *capability.HandoffGrant, err error) {
	release, err := s.d.Lifetime.Hold(ctx)
	if err != nil {
		return none, nil, err
	}
	defer release()
	grant, err = s.control(ctx, c.Caller)
	if err != nil {
		return none, nil, err
	}
	binding := grant.Selection.Binding()
	if c.ProjectID != binding.ProjectID {
		return none, nil, task.ErrNotFound
	}
	if !grant.Capabilities.Create {
		return none, nil, task.ErrUnsupported
	}
	if err := s.idle(ctx, grant); err != nil {
		return none, nil, err
	}
	// True for this moment only: nothing keeps the folder at the revision.
	if head, err := s.d.Revisions.Head(ctx, binding.Writer); err != nil {
		return none, nil, task.ErrUnavailable
	} else if head != c.ExpectedRevision {
		return none, nil, ErrRevision
	}
	admission := task.AdmissionBinding{OwnerID: s.d.Origin.OwnerID, TaskID: effect.TaskID, TaskEpoch: 1}
	for _, minted := range []*string{&admission.SessionID, &admission.ParticipantID, &admission.TurnID} {
		if *minted, err = s.d.IDs.New(); err != nil {
			return none, nil, task.ErrUnavailable
		}
	}
	effect.Selection = selected(binding)
	receipt, err := s.d.Lifetime.Dispatch(ctx, scope(grant, admission), effect)
	return receipt, grant, err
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
