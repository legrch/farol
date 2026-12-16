package publication

import (
	"context"
	"errors"
	"testing"
	"time"
)

type key struct{}

// A bound ends with its injected timer as context.WithTimeout ends with its
// deadline, keeps the parent's values and joins its watcher on stop.
func TestBoundExpiresByTheInjectedTimer(t *testing.T) {
	h := newHarness(t)
	parent := context.WithValue(context.Background(), key{}, "value")
	ctx, stop := h.svc.bound(parent, 7*time.Second)
	if ctx.Err() != nil || ctx.Value(key{}) != "value" || len(h.timers.bounds) != 1 || h.timers.bounds[0] != 7*time.Second {
		t.Fatal(ctx.Err(), h.timers.bounds)
	}
	if _, ok := ctx.Deadline(); ok {
		t.Fatal("bound invented a wall deadline")
	}
	h.timers.expire()
	<-ctx.Done()
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatal(ctx.Err())
	}
	stop()
	if h.timers.stopped != 1 || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatal("stop", h.timers.stopped, ctx.Err())
	}
}

// A bound ends with its parent, with the parent's error.
func TestBoundEndsWithItsParent(t *testing.T) {
	h := newHarness(t)
	parent, cancel := context.WithCancel(context.Background())
	ctx, stop := h.svc.bound(parent, time.Second)
	defer stop()
	cancel()
	<-ctx.Done()
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal(ctx.Err())
	}
}

// Stop ends a live bound and withdraws its timer; nothing outlives it.
func TestBoundStopJoinsTheWatcher(t *testing.T) {
	h := newHarness(t)
	ctx, stop := h.svc.bound(context.Background(), time.Second)
	stop()
	select {
	case <-ctx.Done():
	default:
		t.Fatal("stopped bound still live")
	}
	if !errors.Is(ctx.Err(), context.Canceled) || h.timers.stopped != 1 {
		t.Fatal(ctx.Err(), h.timers.stopped)
	}
}

// A bound of an ended parent is ended at once, as a WithTimeout child is.
func TestBoundOfAnEndedParentIsEnded(t *testing.T) {
	h := newHarness(t)
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	ctx, stop := h.svc.bound(parent, time.Second)
	defer stop()
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal(ctx.Err())
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("ended bound not done")
	}
}
