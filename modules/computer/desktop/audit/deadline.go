package audit

import (
	"context"
	"sync"
	"time"

	"github.com/legrch/farol/transport/desktop"
)

// callBound is how long a log call may take before its answer is given up. A
// pipe's client ends the whole pipe over a request it waits longer for.
const callBound = 10 * time.Second

// stalled answers a call whose work has not ended in time, and every call made
// while such work lasts. Whether it takes effect is not known.
const stalled = "OPERATION_LOG_STALLED"

// calls bounds the answers of one backend lifetime's log calls, on every pipe.
type calls struct {
	bound time.Duration
	mu    sync.Mutex
	// late counts the works that passed their bound and have not ended.
	late int
}

// within answers what serve answers, or that the log is stalled. The work goes
// on past a given up answer, holding what it holds; its end is not reported.
func (c *calls) within(ctx context.Context, serve func(context.Context) (*desktop.Outcome, error)) (*desktop.Outcome, error) {
	c.mu.Lock()
	late := c.late
	c.mu.Unlock()
	if late > 0 {
		return &desktop.Outcome{Status: "unknown", Code: stalled}, nil
	}
	var outcome *desktop.Outcome
	var err error
	done, ended, given := make(chan struct{}), false, false
	go func() {
		defer close(done)
		outcome, err = serve(context.WithoutCancel(ctx))
		c.mu.Lock()
		defer c.mu.Unlock()
		ended = true
		if given {
			c.late--
		}
	}()
	timer := time.NewTimer(c.bound)
	defer timer.Stop()
	select {
	case <-done:
		return outcome, err
	case <-timer.C:
	case <-ctx.Done():
	}
	c.mu.Lock()
	if !ended {
		given = true
		c.late++
		c.mu.Unlock()
		return &desktop.Outcome{Status: "unknown", Code: stalled}, nil
	}
	c.mu.Unlock()
	<-done
	return outcome, err
}

// timed is method with its answer bounded.
func (c *calls) timed(method desktop.Method) desktop.Method {
	serve := method.Handle
	method.Handle = func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		return c.within(ctx, func(ctx context.Context) (*desktop.Outcome, error) { return serve(ctx, request) })
	}
	return method
}
