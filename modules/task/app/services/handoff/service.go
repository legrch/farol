// Package handoff lets the participant of a granted connector see the owner's
// coding tasks that no Chat turn started, and start one. The rules of who may
// see and do what are here; how a task is written stays with the Task service.
//
// "Accepted" says that the journal has the intent. "Started" is another fact: a
// known receipt that names a Codex turn.
package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/domain/task"
)

var (
	// ErrRevision refuses a create for another revision than the folder is at.
	ErrRevision = errors.New("TASK_REVISION_CHANGED")
	// ErrBusy refuses a second worker in a folder whose task is running, or may be.
	ErrBusy = errors.New("TASK_PROJECT_BUSY")
)

// Dependencies are the ports of one profile lifetime. Origin is that lifetime's.
type Dependencies struct {
	Origin    clientport.ProfileOrigin
	Journal   repo.ProfileJournal
	Lifetime  capability.HandoffLifetime
	Grants    capability.HandoffGrants
	Revisions clientport.Revisions
	IDs       clientport.IDs
	Clock     clientport.Clock
}

type Service struct{ d Dependencies }

func New(d Dependencies) (*Service, error) {
	if d.Origin == (clientport.ProfileOrigin{}) || d.Journal == nil || d.Lifetime == nil || d.Grants == nil || d.Revisions == nil || d.IDs == nil || d.Clock == nil {
		return nil, task.ErrUnavailable
	}
	return &Service{d: d}, nil
}

// enter asks the caller, then reads the live grant. Nothing is read for a caller
// that may not see.
func (s *Service) enter(ctx context.Context, caller capability.HandoffCaller) (*capability.HandoffGrant, error) {
	if caller == nil {
		return nil, task.ErrUnavailable
	}
	if err := caller(ctx); err != nil {
		return nil, err
	}
	grant, err := s.d.Grants.Current(ctx)
	if err != nil || grant == nil || grant.Selection == nil || grant.Authority == nil || grant.Origin != s.d.Origin || !grant.See || !s.d.Clock.Now().Before(grant.ExpiresAt) {
		return nil, task.ErrUnavailable
	}
	return grant, nil
}

// disclose is asked last before an answer: the grant may have been withdrawn, or
// the caller gone, while it was read.
func (s *Service) disclose(ctx context.Context, caller capability.HandoffCaller, grant *capability.HandoffGrant) error {
	if !s.d.Clock.Now().Before(grant.ExpiresAt) {
		return task.ErrUnavailable
	}
	if err := grant.Authority.Recheck(ctx, grant.Selection.Binding()); err != nil {
		return err
	}
	return caller(ctx)
}

// visible is the one rule of what a grant shows: a task of this owner, started
// by no Chat turn, under exactly the granted project, folder, model and policy.
func (s *Service) visible(grant *capability.HandoffGrant, binding task.Binding, parent task.Parent, admission task.AdmissionBinding) bool {
	return parent == (task.Parent{}) && admission.OwnerID == s.d.Origin.OwnerID && binding == grant.Selection.Binding()
}

// find reads a visible task. A hidden one answers as one that never was.
func (s *Service) find(ctx context.Context, grant *capability.HandoffGrant, taskID string) (*repo.Snapshot, error) {
	if !task.ID(taskID) {
		return nil, task.ErrInvalid
	}
	found, err := s.d.Journal.Read(ctx, taskID)
	if err != nil {
		return nil, task.ErrUnknown
	}
	if found == nil || !s.visible(grant, found.Task.Binding, found.Task.Parent, found.Task.Admission.Binding) {
		return nil, task.ErrNotFound
	}
	return found, nil
}

// operation is find for an operation.
func (s *Service) operation(ctx context.Context, grant *capability.HandoffGrant, operationID string) (*repo.Operation, error) {
	if !task.ID(operationID) {
		return nil, task.ErrInvalid
	}
	found, err := s.d.Journal.Lookup(ctx, operationID)
	if err != nil {
		return nil, task.ErrUnknown
	}
	if found == nil || !s.visible(grant, found.Intent.Binding, found.Intent.Parent, found.Intent.Admission) {
		return nil, task.ErrNotFound
	}
	return found, nil
}

// scope rebuilds the turn of a stored admission, in this run or an earlier one.
func scope(grant *capability.HandoffGrant, a task.AdmissionBinding) capability.HandoffScope {
	return capability.HandoffScope{Grant: grant, Turn: task.CurrentBinding{OwnerID: a.OwnerID, SessionID: a.SessionID, TaskID: a.TaskID, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantID, TurnID: a.TurnID}}
}

// observe asks Codex about a running turn and stores what it saw. A pending
// operation is left as it is: its outcome is not known. The caller holds the
// lifetime's turnstile.
func (s *Service) observe(ctx context.Context, grant *capability.HandoffGrant, before *repo.Snapshot) (*repo.Snapshot, error) {
	if before.Pending != "" || before.Task.Lifecycle != task.Running {
		return before, nil
	}
	err := s.d.Lifetime.Read(ctx, scope(grant, before.Task.Admission.Binding), func(ctx context.Context, turn capability.HandoffTurn, _ repo.SelectedJournal) error {
		return turn.Status(ctx, before.Task.ID)
	})
	if err != nil {
		return nil, task.ErrUnknown
	}
	return s.find(ctx, grant, before.Task.ID)
}

// latest is find with an observation, unless a change is being made right now:
// then the journal is as new as an answer can be.
func (s *Service) latest(ctx context.Context, grant *capability.HandoffGrant, taskID string) (*repo.Snapshot, error) {
	if release := s.d.Lifetime.TryHold(ctx); release != nil {
		defer release()
		found, err := s.find(ctx, grant, taskID)
		if err != nil {
			return nil, err
		}
		return s.observe(ctx, grant, found)
	}
	return s.find(ctx, grant, taskID)
}
