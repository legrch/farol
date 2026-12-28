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

// Settle takes no call any more and waits for the changes under way, which is
// the first part of Retire and of its budget. The run asks for it alone where it
// then withdraws the publication: what a change came to is recorded under that.
func (r *Run) Settle(ctx context.Context) {
	if r == nil {
		return
	}
	r.settling.do(func() {
		r.mu.lock()
		r.closed = true
		changes := r.changes.drained()
		r.mu.unlock()
		began := r.clock.Now()
		wait, cancel := r.within(ctx, began.Add(r.patience))
		defer cancel()
		r.settled = await(wait, changes)
		r.left = r.total - r.clock.Now().Sub(began)
	})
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

// underWay counts calls under the gate of the run, so that whether one is under
// way is known at once and not when a waiting goroutine runs.
type underWay struct {
	count int
	empty chan struct{} // closed as the last of them returns
}

func (u *underWay) add() {
	if u.count == 0 {
		u.empty = make(chan struct{})
	}
	u.count++
}

func (u *underWay) done() {
	u.count--
	if u.count == 0 {
		close(u.empty)
	}
}

// drained is closed once none is under way, which it is already where none is.
// It is asked for once no more are taken.
func (u *underWay) drained() <-chan struct{} {
	if u.empty == nil {
		u.empty = make(chan struct{})
		close(u.empty)
	}
	return u.empty
}

// await is true once done is closed. One already closed wins over an ended ctx.
func await(ctx context.Context, done <-chan struct{}) bool {
	if closed(done) {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return closed(done)
	}
}

func closed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}
