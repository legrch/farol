package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// visible is the one rule of what a grant shows: a task of this owner, started
// by no Chat turn, under the granted project, folder, model and policy.
func (s *Service) visible(grant *capability.HandoffGrant, binding task.Binding, parent task.Parent, admission task.AdmissionBinding) bool {
	return task.Owned(s.d.Origin.OwnerID, parent, admission) && grant.Selection.Binding().Same(binding)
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
		return nil, task.Absent(s.d.Journal.Fenced())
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
		return nil, task.Absent(s.d.Journal.Fenced())
	}
	return found, nil
}

// Row is a task as the journal has it. DispatchID is empty until its first turn
// is known; Pending is the action whose outcome is not known.
type Row struct {
	TaskID, DispatchID string
	Lifecycle          task.Lifecycle
	Pending            task.Action
	CancelRequested    bool
	Revision           uint64
}

func row(found repo.ProfileTask) Row {
	t := found.Snapshot.Task
	return Row{TaskID: t.ID, DispatchID: t.DispatchID, Lifecycle: t.Lifecycle, Pending: found.Pending, CancelRequested: t.CancelRequested, Revision: found.Snapshot.Revision}
}
