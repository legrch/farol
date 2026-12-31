package admission

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (r *Route) Observe(ctx context.Context, before repo.Snapshot, next task.Task) error {
	o := r.owner
	o.write.lock()
	defer o.write.unlock()
	if before.Task.ID != o.taskID || next.ID != o.taskID || before.Task.Admission.Binding != r.binding || next.Admission.Binding != r.binding {
		return domain.ErrIdentity
	}
	if before.Task.Admission.State == task.AdmissionRevoked {
		next.Admission.State = task.AdmissionRevoked
	}
	if next.Admission.State == task.AdmissionActive && before.Task.Admission.State != task.AdmissionActive {
		return domain.ErrState
	}
	if !next.Admission.State.Valid() || (next.Admission.State == task.AdmissionActive && (next.Lifecycle.Terminal() || next.Lifecycle == task.Refused || next.CancelRequested)) {
		r.Fence()
		return domain.ErrState
	}
	terminal := next.Admission.State != task.AdmissionActive
	version, err := r.begin(false, terminal, false)
	if err != nil {
		return err
	}
	if err := o.store.Observe(ctx, before, next); err != nil {
		r.Fence()
		return err
	}
	r.published(version, next.Admission.State, false)
	return nil
}
