package admission

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func (r *Route) Progress(ctx context.Context, p repo.ProgressParams) error {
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
	current, err := r.Read(ctx, o.taskID)
	if err != nil {
		return err
	}
	if current == nil {
		r.Fence()
		return domain.ErrUnknown
	}
	version, err := r.begin(false, false, false)
	if err != nil {
		return err
	}
	if err := o.store.Progress(ctx, p); err != nil {
		r.Fence()
		return err
	}
	// A stop, or a revoke while the operation is pending, has ended the
	// admission: the route returns to that state. Left unavailable until Finish,
	// it would refuse the turn's end, which may follow this acknowledgement.
	r.published(version, current.Task.Admission().State, false)
	return nil
}
