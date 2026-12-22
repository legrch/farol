package outcome

import (
	"context"
	"time"
)

// Bound enforces the fixed absolute bound even when a context's timer
// or Err lags. A nil context or a zero bound is refused.
func Bound(ctx context.Context, until time.Time, now func() time.Time) error {
	if ctx == nil || until.IsZero() {
		return Fail(false)
	}
	var late error
	if !now().Before(until) {
		late = context.DeadlineExceeded
	}
	if d, ok := ctx.Deadline(); ok && !now().Before(d) {
		late = context.DeadlineExceeded
	}
	return Join(false, ctx.Err(), context.Cause(ctx), late)
}
