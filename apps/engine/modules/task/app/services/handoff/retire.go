package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Retire takes no call any more, waits for the changes under way, ends the
// lifetime, which cuts the reads, and joins them, all within one budget. Of those
// changes only a stop still sends anything. A change or a call that outlasts its
// wait leaves the outcome unknown; the lifetime ends all the same, and its end
// fences what that call can still write. The handoff is ended once: every later
// Retire tells what the first did.
func (r *Run) Retire(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.ending.do(func() { r.told = r.end(ctx) })
	return r.told
}

func (r *Run) end(ctx context.Context) error {
	r.Settle(ctx)
	r.mu.lock()
	// Without the connector's operations only an owner's call opens a lifetime.
	// Where there was none, the end of the lifetime is not the handoff's to bring
	// on.
	used := r.rights.See || r.ownerCalled
	calls := r.calls.drained()
	r.mu.unlock()
	if !used {
		return nil
	}
	// The end of the lifetime is not cut short by the wait for the changes.
	bounded, stop := r.within(context.WithoutCancel(ctx), r.clock.Now().Add(r.left))
	defer stop()
	var unfinished error
	if !r.settled {
		unfinished = task.ErrUnknown
	}
	return errors.Join(unfinished, r.retire(bounded, func(ctx context.Context) bool { return await(ctx, calls) }))
}

// retiring says that the end of the handoff began.
func (r *Run) retiring() bool {
	r.mu.lock()
	defer r.mu.unlock()
	return r.closed
}
