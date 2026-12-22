package updater

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/release/app/port"
	release "github.com/legrch/farol/modules/release/domain"
	releasestate "github.com/legrch/farol/modules/release/infra/native/state"
	kitclock "github.com/legrch/farol/pkg/clock"
)

// Clock is the updater's wall time, cancelable sleep and effective context
// (port.UpdaterClock and port.ProcessWaitClock).
type Clock struct{ kitclock.System }

var _ port.UpdaterClock = Clock{}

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

// Gates returns a fresh private gate on each call (port.UpdaterGates).
type Gates struct{}

var _ port.UpdaterGates = Gates{}

func (Gates) Gate() release.StateGate { return releasestate.New() }
