package audit

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// ErrStalled answers a call whose work began and has not ended in time. Whether
// it takes effect is not known.
var ErrStalled = failure.New(failure.Unknown, "OPERATION_LOG_STALLED")

// errBusy answers a call that was not begun, as a full pipe does: a writer keeps
// what it sent and asks again.
var errBusy = failure.New(failure.Unavailable, "handler_backpressure")

// callBound is how long a log call may take before its answer is given up. A
// pipe's client ends the whole pipe over a request it waits longer for.
const callBound = 10 * time.Second

// LifetimeDependencies are the log, the timers that bound every wait for it, and
// the gate of the count of its calls. That gate is not the log's: a write that is
// stuck holds the log's.
type LifetimeDependencies struct {
	Log    *Service
	Timers client.Timers
	Gate   Gate
}

// Lifetime is the log as one running backend serves it: the background work that
// reads how started processes ended, and the bound of every call. No caller waits
// for the log longer than that, and while the work of one call is late no other is
// begun. A closing backend ends the background work first and then flushes.
type Lifetime struct {
	LifetimeDependencies

	runner *runner
	calls  *calls
}

// Open starts the background work, which ends with ctx or with the lifetime. A
// launch with no log has no work to start, and its calls are refused.
func Open(ctx context.Context, d LifetimeDependencies) *Lifetime {
	l := &Lifetime{LifetimeDependencies: d, calls: &calls{gate: d.Gate, timers: d.Timers}}
	if d.Log.Repository != nil {
		// A turn that fails changes nothing and the next one starts afresh.
		l.runner = run(ctx, d.Timers, func(ctx context.Context) {
			d.Log.lost(l.calls.owed())
			_, _ = d.Log.Observe(ctx, ObserveCommand{})
		})
	}
	return l
}

// record writes one row of the engine's own, for a caller that waits until ctx
// ends and goes on whatever became of it. The work goes on past that, and ended
// says when it is over. A row that has no turn is lost and counted; none is
// written twice. A closed log still takes it.
func (l *Lifetime) record(ctx context.Context, row audit.Item, ended func()) {
	_, err := begin(ctx, context.WithoutCancel(ctx), l.calls, true, func(ctx context.Context, _ func() bool) (*AppendResult, error) {
		defer ended()
		return l.Log.Append(ctx, AppendCommand{Items: []audit.Item{row}})
	})
	if errors.Is(err, errBusy) {
		ended()
		l.calls.lose(row)
	}
}
