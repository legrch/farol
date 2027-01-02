package admission

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func (r *Route) RecordProgress(ctx context.Context, p repoport.RecordProgressParams) error {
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
	current, err := r.FindTask(ctx, o.taskID)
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
	if err := o.store.RecordProgress(ctx, p); err != nil {
		r.Fence()
		return err
	}
	// A pending stop has ended the admission: the route returns to that state.
	// Left unavailable until Finish, it would refuse the turn's end, which may
	// follow this acknowledgement.
	r.published(version, current.Task.Admission().State, false)
	return nil
}
