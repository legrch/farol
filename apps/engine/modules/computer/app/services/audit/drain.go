package audit

import (
	"context"
	"time"
)

// DrainResult reports whether the counters were stored, and whether the
// background work ended in time.
type DrainResult struct{ Saved, Drained bool }

// Drain is the flush of a closing backend. The background work ends first, so
// that what it appends is on disk before the answer, and then the record of the
// core's own stop begins.
func (l *Lifetime) Drain(ctx context.Context, command FlushCommand) (*DrainResult, error) {
	drained := l.end(ctx, drainBound)
	return writing(ctx, l.calls, func(ctx context.Context, _ func() bool) (*DrainResult, error) {
		// A start that is not written is already counted and never holds the
		// flush back.
		l.Log.lost(l.calls.owed())
		_, _ = l.Log.Stop(ctx, StopCommand{})
		flushed, err := l.Log.Flush(ctx, command)
		if err != nil {
			return nil, err
		}
		return &DrainResult{Saved: flushed.Saved, Drained: drained}, nil
	})
}

// Close ends the background work of a closing backend and joins the calls'.
// After it no call begins.
func (l *Lifetime) Close() {
	l.end(context.Background(), stopBound)
	ctx, cancel := within(context.Background(), l.Timers, joinBound)
	defer cancel()
	l.calls.join(ctx)
}

// Stopped records the end of the stop that Drain began, after the other owners
// closed; confirmed is that all of them did. A closed log still takes it, and one
// that is stalled keeps only the start.
func (l *Lifetime) Stopped(confirmed bool) {
	ctx, cancel := within(context.Background(), l.Timers, stoppedBound)
	defer cancel()
	_, _ = begin(ctx, context.Background(), l.calls, true, func(ctx context.Context, _ func() bool) (*StoppedResult, error) {
		l.Log.lost(l.calls.owed())
		return l.Log.Stopped(ctx, StoppedCommand{Confirmed: confirmed})
	})
}

// end ends the background work, reporting whether it ended within bound.
func (l *Lifetime) end(ctx context.Context, bound time.Duration) bool {
	ctx, cancel := within(ctx, l.Timers, bound)
	defer cancel()
	return l.runner.stop(ctx)
}

const (
	// stopBound is how long a closing backend waits for the background turn.
	stopBound = 2 * time.Second
	// drainBound is how long the closing flush waits for it: the writer's own
	// wait for the answer is as short.
	drainBound = 500 * time.Millisecond
	// stoppedBound is how long a closing backend waits to record the end of its
	// own stop. The desktop ends a core one second after closing its pipe.
	stoppedBound = 300 * time.Millisecond
	// joinBound is how long a closing backend waits for the calls' work before
	// the owners it uses are released, within the same second.
	joinBound = 500 * time.Millisecond
)
