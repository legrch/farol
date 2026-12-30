package handoff

import (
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
