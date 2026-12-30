package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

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

// controls are the granted actions: none without the right to control.
func controls(grant *capability.HandoffGrant) task.Capabilities {
	if !grant.Control {
		return task.Capabilities{}
	}
	return grant.Capabilities
}

// now is what the granted actions come to for a task as it stands: only a stop
// while an outcome is unknown, no message after a restart or an unknown outcome,
// which both end the admission, and none for a task of a volume that was
// renumbered since: Codex is written to only under the binding the task was
// started with. A turn whose end was reported takes no stop, although Codex may
// still list it as running.
func (s *Service) now(ctx context.Context, grant *capability.HandoffGrant, found *repo.Snapshot) task.Capabilities {
	if !grant.Control || found.Task.Binding != grant.Selection.Binding() {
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
