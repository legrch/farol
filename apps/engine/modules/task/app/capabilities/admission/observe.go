package admission

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (r *Route) Observe(ctx context.Context, p repo.ObserveParams) error {
	o := r.owner
	o.write.lock()
	defer o.write.unlock()
	if p.Snapshot.Task.ID != o.taskID || p.Task.ID != o.taskID || p.Snapshot.Task.Admission.Binding != r.binding || p.Task.Admission.Binding != r.binding {
		return domain.ErrIdentity
	}
	if p.Snapshot.Task.Admission.State == task.AdmissionRevoked {
		p.Task.Admission.State = task.AdmissionRevoked
	}
	if p.Task.Admission.State == task.AdmissionActive && p.Snapshot.Task.Admission.State != task.AdmissionActive {
		return domain.ErrState
	}
	if !p.Task.Admission.State.Valid() || (p.Task.Admission.State == task.AdmissionActive && (p.Task.Lifecycle.Terminal() || p.Task.Lifecycle == task.Refused || p.Task.CancelRequested)) {
		r.Fence()
		return domain.ErrState
	}
	terminal := p.Task.Admission.State != task.AdmissionActive
	version, err := r.begin(false, terminal, false)
	if err != nil {
		return err
	}
	if err := o.store.Observe(ctx, p); err != nil {
		r.Fence()
		return err
	}
	r.published(version, p.Task.Admission.State, false)
	return nil
}
