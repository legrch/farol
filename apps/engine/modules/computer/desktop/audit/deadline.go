package audit

import (
	"context"
	"sync"
	"time"

	"github.com/legrch/farol/pkg/envelope"
)

// callBound is how long a log call may take before its answer is given up. A
// pipe's client ends the whole pipe over a request it waits longer for.
const callBound = 10 * time.Second

// stalled answers a call whose work began and has not ended in time. Whether it
// takes effect is not known.
const stalled = "OPERATION_LOG_STALLED"

// calls bounds the answers of one backend lifetime's log calls, on every pipe,
// and counts the work they began.
type calls struct {
	bound time.Duration
	mu    sync.Mutex
	// working counts the works under way, late those of them past their bound.
	working, late int
	closed        bool
	// idle is closed when no work is left, while a close waits for that.
	idle chan struct{}
}

type work func(context.Context) (*envelope.Outcome, error)

type givenUpKey struct{}

// givenUp tells work begun here whether its answer was given up as stalled, and
// is nil for any other work. An answer once given up stays so.
func givenUp(ctx context.Context) func() bool {
	asked, _ := ctx.Value(givenUpKey{}).(func() bool)
	return asked
}

// notRun answers a call that was not begun, as a full pipe does: a writer keeps
// what it sent and asks again.
func notRun() *envelope.Outcome {
	return &envelope.Outcome{Status: "unavailable", Code: "handler_backpressure"}
}

// write answers what serve, which writes the log, answers, or that the log is
// stalled. The work goes on past a given up answer, holding what it holds; its
// end is not reported.
func (c *calls) write(ctx context.Context, serve work) (*envelope.Outcome, error) {
	return c.begin(ctx, context.WithoutCancel(ctx), false, serve)
}

// read is write for work that only reads: its context ends with the answer, so
// that it asks nothing more of anyone once nobody waits.
func (c *calls) read(ctx context.Context, serve work) (*envelope.Outcome, error) {
	running, cancel := context.WithCancel(ctx)
	defer cancel()
	return c.begin(ctx, running, false, serve)
}

// begin runs serve under running and waits for it while waiting lasts and the
// bound has not passed. own marks the backend's last record, which a closed log
// still takes.
func (c *calls) begin(waiting, running context.Context, own bool, serve work) (*envelope.Outcome, error) {
	c.mu.Lock()
	if c.closed && !own || c.late > 0 {
		c.mu.Unlock()
		return notRun(), nil
	}
	c.working++
	c.mu.Unlock()
	var outcome *envelope.Outcome
	var err error
	done, ended, overdue := make(chan struct{}), false, false
	running = context.WithValue(running, givenUpKey{}, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return overdue
	})
	go func() {
		defer close(done)
		outcome, err = serve(running)
		c.mu.Lock()
		defer c.mu.Unlock()
		ended = true
		if overdue {
			c.late--
		}
		if c.working--; c.working == 0 && c.idle != nil {
			close(c.idle)
			c.idle = nil
		}
	}()
	timer := time.NewTimer(c.bound)
	defer timer.Stop()
	passed := false
	select {
	case <-done:
		return outcome, err
	case <-timer.C:
		passed = true
	case <-waiting.Done():
	}
	c.mu.Lock()
	if !ended {
		if passed {
			overdue = true
			c.late++
		}
		c.mu.Unlock()
		return &envelope.Outcome{Status: "unknown", Code: stalled}, nil
	}
	c.mu.Unlock()
	<-done
	return outcome, err
}

// join refuses further work and waits for what is under way, until ctx ends.
func (c *calls) join(ctx context.Context) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.closed = true
	if c.working == 0 {
		c.mu.Unlock()
		return
	}
	if c.idle == nil {
		c.idle = make(chan struct{})
	}
	idle := c.idle
	c.mu.Unlock()
	select {
	case <-idle:
	case <-ctx.Done():
	}
}

// writes is method, which writes the log, with its answer bounded.
func (c *calls) writes(method envelope.Method) envelope.Method { return timed(method, c.write) }

// reads is method, which only reads, with its answer bounded.
func (c *calls) reads(method envelope.Method) envelope.Method { return timed(method, c.read) }

func timed(method envelope.Method, bounded func(context.Context, work) (*envelope.Outcome, error)) envelope.Method {
	serve := method.Handle
	method.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		return bounded(ctx, func(ctx context.Context) (*envelope.Outcome, error) { return serve(ctx, request) })
	}
	return method
}
