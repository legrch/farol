package handoff

import (
	"context"
)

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
		if r.stopReading != nil {
			r.stopReading()
		}
		changes := r.changes.drained()
		r.mu.unlock()
		began := r.clock.Now()
		wait, cancel := r.within(ctx, began.Add(r.patience))
		defer cancel()
		r.settled = await(wait, changes)
		r.left = r.total - r.clock.Now().Sub(began)
	})
}
