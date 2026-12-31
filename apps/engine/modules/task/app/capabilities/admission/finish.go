package admission

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (r *Route) Finish(ctx context.Context, p repo.FinishParams) error {
	o := r.owner
	o.write.lock()
	defer o.write.unlock()
	op, err := r.operation(ctx, p.OperationID)
	if err != nil {
		return err
	}
	if op == nil || op.Settled {
		return domain.ErrState
	}
	if p.Task.ID != o.taskID || p.Task.Admission.Binding != r.binding {
		return domain.ErrIdentity
	}
	current, err := r.Read(ctx, o.taskID)
	if err != nil {
		return err
	}
	if current == nil || current.Pending != p.OperationID || current.Task.Admission.Binding != r.binding {
		return domain.ErrState
	}
	// A completion after durable revoke must retain the revoked admission even
	// when its known provider receipt still reports a running task.
	if current.Task.Admission.State == task.AdmissionRevoked || (current.Task.Admission.State == task.AdmissionClosed && p.Task.Admission.State == task.AdmissionActive) {
		p.Task.Admission.State = current.Task.Admission.State
	}
	if p.Receipt.State != task.Known && p.Receipt.State != task.Rejected {
		r.Fence()
		return domain.ErrUnknown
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
	if err := o.store.Finish(ctx, p); err != nil {
		r.Fence()
		return err
	}
	r.published(version, p.Task.Admission.State, false)
	return nil
}
