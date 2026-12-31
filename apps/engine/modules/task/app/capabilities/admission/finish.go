package admission

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (r *Route) Finish(ctx context.Context, id string, receipt task.Receipt, next task.Task) error {
	o := r.owner
	o.write.lock()
	defer o.write.unlock()
	op, err := r.operation(ctx, id)
	if err != nil {
		return err
	}
	if op == nil || op.Settled {
		return domain.ErrState
	}
	if next.ID != o.taskID || next.Admission.Binding != r.binding {
		return domain.ErrIdentity
	}
	current, err := r.Read(ctx, o.taskID)
	if err != nil {
		return err
	}
	if current == nil || current.Pending != id || current.Task.Admission.Binding != r.binding {
		return domain.ErrState
	}
	// A completion after durable revoke must retain the revoked admission even
	// when its known provider receipt still reports a running task.
	if current.Task.Admission.State == task.AdmissionRevoked || (current.Task.Admission.State == task.AdmissionClosed && next.Admission.State == task.AdmissionActive) {
		next.Admission.State = current.Task.Admission.State
	}
	if receipt.State != task.Known && receipt.State != task.Rejected {
		r.Fence()
		return domain.ErrUnknown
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
	if err := o.store.Finish(ctx, id, receipt, next); err != nil {
		r.Fence()
		return err
	}
	r.published(version, next.Admission.State, false)
	return nil
}
