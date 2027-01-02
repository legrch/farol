// Package operations is the operations log as one running backend serves it: the
// background work that reads how started processes ended, and the bound of every
// call. No caller waits for the log longer than that, and while the work of one
// call is late no other is begun. A closing backend ends the background work
// first and then flushes.
package operations

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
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

// tick is how often the ends of started processes are looked at.
const tick = 1500 * time.Millisecond

// Deps are the log, the timers that bound every wait for it, and the
// gate of the count of its calls. That gate is not the log's: a write that is
// stuck holds the log's.
type Deps struct {
	Log    capabilityport.AuditLog
	Timers clientport.Timers
	// Gate orders the count of the calls.
	Gate gate.Gate
	// Now dates the rows of the engine's own.
	Now func() time.Time
	// Stored says that this launch has a directory for the log. Without one
	// there is no background work to start.
	Stored bool
}

var _ capabilityport.OperationsLog = (*Capability)(nil)

// Capability serves the log of one running backend.
type Capability struct {
	Deps

	runner *runner
	calls  *calls
	// turn is filled while a row of the engine's own is being written.
	turn chan struct{}
}

// New starts the background work, which ends with ctx or with the capability. A
// launch with no log has no work to start, and its calls are refused.
func New(ctx context.Context, d Deps) *Capability {
	c := &Capability{
		Deps: d,
		calls: &calls{
			gate:   d.Gate,
			timers: d.Timers,
		},
		turn: make(chan struct{}, 1),
	}
	if d.Stored {
		// A turn that fails changes nothing and the next one starts afresh.
		c.runner = run(ctx, d.Timers, func(ctx context.Context) {
			d.Log.Lost(c.calls.owed())
			_, _ = d.Log.Observe(ctx)
		})
	}
	return c
}

// runner drives the background work of one backend lifetime.
type runner struct {
	cancel context.CancelFunc
	// first is filled by the first stop, which closes asked.
	first chan struct{}
	asked chan struct{}
	done  chan struct{}
}

// run makes a turn at each tick until lifetime ends or stop is called.
func run(lifetime context.Context, timers clientport.Timers, turn func(context.Context)) *runner {
	ctx, cancel := context.WithCancel(lifetime)
	r := &runner{
		cancel: cancel,
		first:  make(chan struct{}, 1),
		asked:  make(chan struct{}),
		done:   make(chan struct{}),
	}
	due, end := timers.Ticker(tick)
	go func() {
		defer close(r.done)
		defer cancel()
		defer end()
		for {
			select {
			case <-ctx.Done():
				return
			case <-r.asked:
				return
			case <-due:
				// A tick may have been waiting beside the end.
				select {
				case <-ctx.Done():
					return
				case <-r.asked:
					return
				default:
					turn(ctx)
				}
			}
		}
	}()
	return r
}

// stop starts no further turn and waits for the one in progress, so that an end
// it has already read is still recorded. Where ctx ends first that turn is
// cancelled and stop reports false. There is nothing to stop where no work was
// started.
func (r *runner) stop(ctx context.Context) bool {
	if r == nil {
		return true
	}
	select {
	case r.first <- struct{}{}:
		close(r.asked)
	default:
	}
	select {
	case <-r.done:
		return true
	case <-ctx.Done():
		r.cancel()
		return false
	}
}

// calls bounds the answers of one backend lifetime's log calls, on every pipe,
// and counts the work they began.
type calls struct {
	timers clientport.Timers
	// gate guards the rest.
	gate gate.Gate
	// working counts the works under way, late those of them past their bound.
	working int
	late    int
	closed  bool
	// lost counts the rows this backend had no turn to write, until the log takes
	// the count.
	lost audit.Counters
	// idle is closed when no work is left, while a close waits for that.
	idle chan struct{}
}

// work is what one call does. givenUp tells it whether its answer was given up
// as stalled, and settles that: an answer once given up stays so, and one that
// was not by then is waited for, so nothing may wait after the question.
type work[T any] func(ctx context.Context, givenUp func() bool) (*T, error)

// writing answers what serve, which writes the log, answers, or that the log is
// stalled. The work goes on past a given up answer, holding what it holds; its
// end is not reported.
func writing[T any](ctx context.Context, c *calls, serve work[T]) (*T, error) {
	return begin(ctx, context.WithoutCancel(ctx), c, false, serve)
}

// reading is writing for work that only reads: its context ends with the answer, so
// that it asks nothing more of anyone once nobody waits.
func reading[T any](ctx context.Context, c *calls, serve func(context.Context) (*T, error)) (*T, error) {
	running, cancel := context.WithCancel(ctx)
	defer cancel()
	return begin(ctx, running, c, false, func(ctx context.Context, _ func() bool) (*T, error) { return serve(ctx) })
}

// begin runs serve under running and waits for it while waiting lasts and the
// bound has not passed. own marks the backend's last record, which a closed log
// still takes.
func begin[T any](waiting, running context.Context, c *calls, own bool, serve work[T]) (*T, error) {
	c.gate.Lock()
	if c.closed && !own || c.late > 0 {
		c.gate.Unlock()
		return nil, errBusy
	}
	c.working++
	c.gate.Unlock()
	var result *T
	var err error
	done, ended, overdue, settled := make(chan struct{}), false, false, false
	givenUp := func() bool {
		c.gate.Lock()
		defer c.gate.Unlock()
		settled = !overdue
		return overdue
	}
	go func() {
		defer close(done)
		result, err = serve(running, givenUp)
		c.gate.Lock()
		defer c.gate.Unlock()
		ended = true
		if overdue {
			c.late--
		}
		if c.working--; c.working == 0 && c.idle != nil {
			close(c.idle)
			c.idle = nil
		}
	}()
	due, stop := c.timers.Timer(callBound)
	defer stop()
	passed := false
	select {
	case <-done:
		return result, err
	case <-due:
		passed = true
	case <-waiting.Done():
	}
	c.gate.Lock()
	if !ended && !settled {
		if passed {
			overdue = true
			c.late++
		}
		c.gate.Unlock()
		return nil, ErrStalled
	}
	c.gate.Unlock()
	<-done
	return result, err
}

// owed takes what was lost since it was last asked.
func (c *calls) owed() audit.Counters {
	c.gate.Lock()
	defer c.gate.Unlock()
	lost := c.lost
	c.lost = audit.Counters{}
	return lost
}

// within is ctx that also ends once bound has passed.
func within(ctx context.Context, timers clientport.Timers, bound time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	due, stop := timers.Timer(bound)
	go func() {
		defer stop()
		select {
		case <-due:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// end ends the background work, reporting whether it ended within bound.
func (c *Capability) end(ctx context.Context, bound time.Duration) bool {
	ctx, cancel := within(ctx, c.Timers, bound)
	defer cancel()
	return c.runner.stop(ctx)
}
