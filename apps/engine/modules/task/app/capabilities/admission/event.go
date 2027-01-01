package admission

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (r *Route) RecordEvent(ctx context.Context, e task.ExecutionEvent) error {
	o := r.owner
	o.write.Lock()
	defer o.write.Unlock()
	op, err := r.operation(ctx, e.DispatchID)
	if err != nil {
		return err
	}
	if op == nil || e.RunID != o.taskID {
		return domain.ErrIdentity
	}
	// Read the current publication token without changing admission. Fence can
	// invalidate it during IO; metadata never republishes a positive projection.
	o.gate.Lock()
	version := o.version
	available := o.binding == r.binding && o.state != unavailable && o.state != absent
	o.gate.Unlock()
	if !available {
		return domain.ErrUnavailable
	}
	if err := o.store.RecordEvent(ctx, e); err != nil {
		if err == domain.ErrUnknown {
			r.Fence()
		}
		return err
	}
	o.gate.Lock()
	current := o.version == version && o.binding == r.binding && o.state != unavailable
	o.gate.Unlock()
	if !current {
		return domain.ErrUnknown
	}
	return nil
}
