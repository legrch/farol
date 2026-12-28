// Package handoff lets the participant of a granted connector see the owner's
// coding tasks that no Chat turn started, start one, steer it, follow it up and
// stop it. The rules of who may see and do what are here; how a task is written
// stays with the Task service.
//
// "Accepted" says that the journal has the intent. "Started" is another fact: a
// known receipt that names a Codex turn.
package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ErrRevision refuses a create for another revision than the folder is at.
var ErrRevision = errors.New("TASK_REVISION_CHANGED")

// Dependencies are the ports of one profile lifetime. Origin is that lifetime's.
type Dependencies struct {
	Origin    codexdomain.ProfileOrigin
	Journal   repo.ProfileJournal
	Lifetime  capability.HandoffLifetime
	Grants    capability.HandoffGrants
	Revisions clientport.Revisions
	IDs       clientport.IDs
	Clock     clientport.Clock
}

type Service struct{ d Dependencies }

func New(d Dependencies) (*Service, error) {
	if d.Origin == (codexdomain.ProfileOrigin{}) || d.Journal == nil || d.Lifetime == nil || d.Grants == nil || d.Revisions == nil || d.IDs == nil || d.Clock == nil {
		return nil, task.ErrUnavailable
	}
	return &Service{d: d}, nil
}

// Call is the operations of one caller. It lives for one call of theirs and is
// never stored.
type Call struct {
	s      *Service
	caller capability.HandoffCaller
}

// For binds what asks whether the participant may still make the call.
func For(s *Service, caller capability.HandoffCaller) Call { return Call{s: s, caller: caller} }

// enter asks the caller, then reads the live grant. Nothing is read for a caller
// that may not see.
func (s *Service) enter(ctx context.Context, caller capability.HandoffCaller) (*capability.HandoffGrant, error) {
	if caller == nil {
		return nil, task.ErrUnavailable
	}
	if err := caller(ctx); err != nil {
		return nil, err
	}
	return s.granted(ctx)
}

// granted reads the live grant.
func (s *Service) granted(ctx context.Context) (*capability.HandoffGrant, error) {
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
// by no Chat turn, under the granted project, folder, model and policy.
func (s *Service) visible(grant *capability.HandoffGrant, binding task.Binding, parent task.Parent, admission task.AdmissionBinding) bool {
	return parent == (task.Parent{}) && admission.OwnerID == s.d.Origin.OwnerID && grant.Selection.Binding().Same(binding)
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

// refresh asks Codex about an unknown outcome and a running turn, and stores what
// it saw. Observed says that the task is as it is now: it has ended, or its turn
// was just seen. The caller holds the lifetime's turnstile.
func (s *Service) refresh(ctx context.Context, grant *capability.HandoffGrant, before *repo.Snapshot) (now *repo.Snapshot, observed bool, err error) {
	if before.Pending != "" {
		running := false
		settled, err := s.settle(ctx, grant, before, func(ctx context.Context, turn capability.HandoffTurn, op *repo.Operation) (receipt task.Receipt, err error) {
			receipt, running, err = learn(ctx, turn, grant.Selection.Binding(), op)
			return receipt, err
		})
		if err != nil {
			return before, false, nil
		}
		if before = settled; before.Pending != "" {
			return before, running, nil
		}
	}
	if before.Task.Lifecycle != task.Running {
		return before, true, nil
	}
	failed := s.d.Lifetime.Read(ctx, scope(grant, before.Task.Admission.Binding), func(ctx context.Context, turn capability.HandoffTurn, route repo.SelectedJournal) error {
		seen, err := look(ctx, turn, grant.Selection.Binding(), before.Task.Reference)
		if err != nil {
			return err
		}
		next := before.Task
		next.Lifecycle, next.Result = seen.Lifecycle, seen.Result
		if next.Lifecycle.Terminal() && next.Admission.State == task.AdmissionActive {
			next.Admission.State = task.AdmissionClosed
		}
		return route.Observe(context.WithoutCancel(ctx), *before, next)
	})
	if failed != nil {
		return before, false, nil
	}
	now, err = s.find(ctx, grant, before.Task.ID)
	return now, err == nil, err
}

// look reads one turn, under the binding of today: the volume may have been
// renumbered since the turn was started.
func look(ctx context.Context, turn capability.HandoffTurn, binding task.Binding, at task.Reference) (clientport.Observation, error) {
	seen, err := turn.Observe(ctx, binding, at)
	if err == nil && (seen.Reference != at || seen.Lifecycle != task.Running && !seen.Lifecycle.Terminal()) {
		err = task.ErrIdentity
	}
	return seen, err
}

// latest is find with a refresh, unless another call changes or observes a task
// right now. Then the journal answers, and a running turn is not observed.
func (s *Service) latest(ctx context.Context, grant *capability.HandoffGrant, taskID string) (*repo.Snapshot, bool, error) {
	release := s.d.Lifetime.TryHold(ctx)
	if release != nil {
		defer release()
	}
	found, err := s.find(ctx, grant, taskID)
	if err != nil {
		return nil, false, err
	}
	if release == nil {
		return found, found.Pending == "" && found.Task.Lifecycle != task.Running, nil
	}
	return s.refresh(ctx, grant, found)
}
