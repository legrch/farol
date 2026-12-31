package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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
		if !t.Occupies(folder, found.Snapshot.Pending, found.ReleasedAt != 0) {
			continue
		}
		if found.Unstarted {
			if err := s.d.Observation.Reject(ctx, found.Snapshot); err != nil {
				return task.ErrBusy
			}
			continue
		}
		if !s.visible(grant, t.Binding, t.Parent, t.Admission.Binding) {
			return task.ErrBusy
		}
		// It may have ended since anybody looked.
		if now, _, err := s.d.Observation.Refresh(ctx, grant, &found.Snapshot); err != nil || now.Task.Occupies(folder, now.Pending, false) {
			return task.ErrBusy
		}
	}
	return nil
}

// visible is the one rule of what a grant shows: a task of this owner, started
// by no Chat turn, under the granted project, folder, model and policy.
func (s *Service) visible(grant *capability.HandoffGrant, binding task.Binding, parent task.Parent, admission task.AdmissionBinding) bool {
	return task.Owned(s.d.Origin.OwnerID, parent, admission) && grant.Selection.Binding().Same(binding)
}
