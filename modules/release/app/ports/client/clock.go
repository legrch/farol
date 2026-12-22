package client

import (
	"context"
	"time"
)

// Clock/timer effects remain outside the pure application owner. Implementations
// must preserve monotonic time in process and honor cancellation while sleeping.
type ProcessWaitClock interface {
	Now() time.Time
	Sleep(context.Context, time.Duration) error
}

type Clock interface{ NowMilliseconds() int64 }

// UpdaterClock is wall time, a cancelable sleep and the effective context of
// one bounded step: ctx bounded by until that also ends with original.
type UpdaterClock interface {
	ProcessWaitClock
	Effective(ctx, original context.Context, until time.Time) (context.Context, context.CancelFunc)
}
