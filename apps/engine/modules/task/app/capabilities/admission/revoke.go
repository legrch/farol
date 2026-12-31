package admission

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Revoke fences BEFORE waiting for any writer or persistence. WithCurrent holds
// no IO lock. Any separate Computer update belongs to the caller after return.
func (r *Route) Revoke(ctx context.Context) error {
	r.Fence()
	o := r.owner
	o.write.lock()
	defer o.write.unlock()
	before, err := r.Read(ctx, o.taskID)
	if err != nil {
		return err
	}
	if before == nil {
		return domain.ErrNotFound
	}
	if before.Task.Admission().Binding != r.binding {
		return domain.ErrIdentity
	}
	if before.Task.Admission().State == task.AdmissionRevoked {
		version, err := r.begin(false, true, false)
		if err != nil {
			return err
		}
		r.published(version, task.AdmissionRevoked, false)
		return nil
	}
	version, err := r.begin(false, true, false)
	if err != nil {
		return err
	}
	if err := o.store.Invalidate(ctx, *before); err != nil {
		r.Fence()
		return err
	}
	r.published(version, task.AdmissionRevoked, false)
	return nil
}
