package admission

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (r *Route) FinishTask(ctx context.Context, p repoport.FinishTaskParams) error {
	o := r.owner
	o.write.Lock()
	defer o.write.Unlock()
	op, err := r.operation(ctx, p.OperationID)
	if err != nil {
		return err
	}
	if op == nil || op.Settled {
		return domain.ErrState
	}
	if p.Task.ID() != o.taskID || p.Task.Admission().Binding != r.binding {
		return domain.ErrIdentity
	}
	current, err := r.FindTask(ctx, o.taskID)
	if err != nil {
		return err
	}
	if current == nil || current.Pending != p.OperationID || current.Task.Admission().Binding != r.binding {
		return domain.ErrState
	}
	p.Task = p.Task.Following(current.Task)
	if p.Receipt.State != task.Known && p.Receipt.State != task.Rejected {
		r.Fence()
		return domain.ErrUnknown
	}
	if !p.Task.AdmissionStands() {
		r.Fence()
		return domain.ErrState
	}
	terminal := p.Task.Admission().State != task.AdmissionActive
	version, err := r.begin(false, terminal, false)
	if err != nil {
		return err
	}
	if err := o.store.FinishTask(ctx, p); err != nil {
		r.Fence()
		return err
	}
	r.published(version, p.Task.Admission().State, false)
	return nil
}
