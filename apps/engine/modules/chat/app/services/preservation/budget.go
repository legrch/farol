package preservation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// budget is one original absolute budget. Its direct time comparison also
// catches an expired context whose timer is delayed.
type budget struct {
	context.Context
	until time.Time
	now   func() time.Time
}

func (c budget) Deadline() (time.Time, bool) { return c.until, true }

func (c budget) Err() error {
	if err := c.Context.Err(); err != nil {
		return err
	}
	if !c.now().Before(c.until) {
		return context.DeadlineExceeded
	}
	return nil
}

// Bind fixes one original absolute budget before qualification or lock
// acquisition. It reads ctx's deadline once and compares now against it
// directly; binding a bound context again returns it unchanged, so a nested
// phase never renews the budget. A nil, unbounded or expired context, or a
// nil clock, is refused.
func Bind(ctx context.Context, now func() time.Time) (context.Context, error) {
	if ctx == nil || now == nil {
		return nil, recovery.Refused
	}
	if original, ok := ctx.(budget); ok {
		if original.Err() != nil {
			return nil, recovery.Refused
		}
		return original, nil
	}
	until, ok := ctx.Deadline()
	if !ok || until.IsZero() {
		return nil, recovery.Refused
	}
	bounded := budget{Context: ctx, until: until, now: now}
	if bounded.Err() != nil {
		return nil, recovery.Refused
	}
	return bounded, nil
}
