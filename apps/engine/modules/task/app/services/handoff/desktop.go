package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Desktop are the owner's own operations as the desktop asks for them, over the
// same lifetime as the connector's. They ask no right, lease or publication of a
// slot.
type Desktop struct{ run *Run }

// Owner is nil where the run was composed without the owner's operations.
func (r *Run) Owner() *Desktop {
	if r == nil || r.owned == nil {
		return nil
	}
	return &Desktop{run: r}
}

func (d *Desktop) List(ctx context.Context) ([]OwnedRow, error) {
	return own(d.run, false, func(owned ownedTasks) ([]OwnedRow, error) { return owned.List(ctx) })
}

// Stop is bounded by its deadline; nothing else of it can end.
func (d *Desktop) Stop(ctx context.Context, c OwnerStop) (*StopResult, error) {
	bounded, cancel, err := d.run.bounded(ctx, c.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	defer cancel()
	return own(d.run, true, func(owned ownedTasks) (*StopResult, error) { return owned.Stop(bounded, c) })
}

// own runs one owner's call over the lifetime.
func own[Out any](r *Run, effect bool, ask func(ownedTasks) (Out, error)) (none Out, err error) {
	if !r.enter(effect, true) {
		return none, task.ErrUnavailable
	}
	defer r.leave(effect)
	owned, err := r.owned()
	if err := failed(err, owned == nil); err != nil {
		return none, err
	}
	out, err := ask(owned)
	if err != nil {
		return none, err
	}
	return out, nil
}
