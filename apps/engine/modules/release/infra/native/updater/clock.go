package updater

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	releasestate "github.com/legrch/farol/apps/engine/modules/release/infra/native/state"
	kitclock "github.com/legrch/farol/pkg/clock"
	"time"
)

// Clock is the updater's wall time, cancelable sleep and effective context
// (client.UpdaterClock and client.ProcessWaitClock). It is also the wall time
// and the timers of the installed updater's controller, whose Timer is the
// system one.
type Clock struct{ kitclock.System }

var (
	_ client.UpdaterClock = Clock{}
	_ client.UpdateClock  = Clock{}
	_ client.UpdateTimers = Clock{}
)

// Milliseconds is the wall time as client.UpdateClock reads it. A time that is
// not after the epoch is a failed read.
func (c Clock) Milliseconds() (int64, bool) {
	now := c.Now().UnixMilli()
	return now, now > 0
}

func (Clock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Effective bounds ctx by until and ends it with original too. The fixed
// absolute boundary is enforced even when a parent's timer or Err lags. A
// later context can shorten the budget, never replace original cancellation.
func (Clock) Effective(ctx, original context.Context, until time.Time) (context.Context, context.CancelFunc) {
	base, cancel := context.WithDeadline(ctx, until)
	stop := context.AfterFunc(original, cancel)
	bound, _ := base.Deadline()
	return bounded{base, original, bound}, func() { stop(); cancel() }
}

type bounded struct {
	context.Context
	original context.Context
	until    time.Time
}

func (c bounded) Err() error {
	if e := c.original.Err(); e != nil {
		return e
	}
	if e := c.Context.Err(); e != nil {
		return e
	}
	if !time.Now().Before(c.until) {
		return context.DeadlineExceeded
	}
	return nil
}

// Gates returns a fresh private gate on each call (capability.UpdaterGates).
type Gates struct{}

var _ capability.UpdaterGates = Gates{}

func (Gates) Gate() release.StateGate { return releasestate.New() }
