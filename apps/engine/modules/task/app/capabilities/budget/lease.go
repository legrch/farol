package budget

import (
	"context"
	"time"
)

// Until keeps the execution of an effect inside the lease it was admitted under,
// with the same time left to settle and to answer in it. An intent stored too late
// to be sent is then a known refusal, not an unknown outcome at the end of the
// lease. It never extends the execution, and cancels nothing.
func (b *Capability) Until(ctx context.Context, lease time.Time) context.Context {
	end := lease.Add(-reserve)
	if execution, ok := ctx.Value(executionKey{}).(time.Time); ok && !end.Before(execution) {
		return ctx
	}
	return context.WithValue(ctx, executionKey{}, end)
}
