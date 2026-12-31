package audit

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// calls bounds the answers of one backend lifetime's log calls, on every pipe,
// and counts the work they began.
type calls struct {
	timers client.Timers
	// gate guards the rest.
	gate Gate
	// working counts the works under way, late those of them past their bound.
	working, late int
	closed        bool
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

// lose counts a row that is not written.
func (c *calls) lose(row audit.Item) {
	event, _ := audit.Observed(row.Event, row.Workspace, nil, "")
	counted := audit.Counters{DroppedEntries: 1}
	if event.Uncertain {
		counted.UnrecordedUncertainEntries = 1
	}
	c.gate.Lock()
	defer c.gate.Unlock()
	c.lost.Add(counted)
}

// owed takes what was lost since it was last asked.
func (c *calls) owed() audit.Counters {
	c.gate.Lock()
	defer c.gate.Unlock()
	lost := c.lost
	c.lost = audit.Counters{}
	return lost
}

// join refuses further work and waits for what is under way, until ctx ends.
func (c *calls) join(ctx context.Context) {
	c.gate.Lock()
	c.closed = true
	if c.working == 0 {
		c.gate.Unlock()
		return
	}
	if c.idle == nil {
		c.idle = make(chan struct{})
	}
	idle := c.idle
	c.gate.Unlock()
	select {
	case <-idle:
	case <-ctx.Done():
	}
}

// within is ctx that also ends once bound has passed.
func within(ctx context.Context, timers client.Timers, bound time.Duration) (context.Context, context.CancelFunc) {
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
