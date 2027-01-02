package publication

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
)

type key struct{}

// newWaits returns waits over the harness's clock and timers, without a
// Capability.
func newWaits(h *harness) waits {
	return waits{
		clock:  currentClockStub(func() clock.Clock { return h }),
		timers: &h.timers,
	}
}

// A bound ends with its injected timer as context.WithTimeout ends with its
// deadline, keeps the parent's values and joins its watcher on stop.
func TestBoundExpiresByTheInjectedTimer(t *testing.T) {
	h := newHarness(t)
	w := newWaits(h)
	h.now = renewalNow
	parent := context.WithValue(context.Background(), key{}, "value")
	ctx, stop := w.bound(parent, 7*time.Second)
	if ctx.Err() != nil || ctx.Value(key{}) != "value" || len(h.timers.bounds) != 1 || h.timers.bounds[0] != 7*time.Second {
		t.Fatal(ctx.Err(), h.timers.bounds)
	}
	if until, ok := ctx.Deadline(); !ok || !until.Equal(renewalNow.Add(7*time.Second)) {
		t.Fatal("bound does not report its deadline", until, ok)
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
	w := newWaits(h)
	parent, cancel := context.WithCancel(context.Background())
	ctx, stop := w.bound(parent, time.Second)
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
	w := newWaits(h)
	ctx, stop := w.bound(context.Background(), time.Second)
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

// A bound of an ended parent is ended at once, as a WithTimeout child is:
// Done is closed on return, before anything asks for the error.
func TestBoundOfAnEndedParentIsEnded(t *testing.T) {
	h := newHarness(t)
	w := newWaits(h)
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	for range 100 {
		ctx, stop := w.bound(parent, time.Second)
		select {
		case <-ctx.Done():
		default:
			t.Fatal("ended bound not done")
		}
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatal(ctx.Err())
		}
		stop()
	}
}

// bounds is a parent that carries a deadline without ever ending.
type bounds struct {
	context.Context
	until time.Time
}

func (b bounds) Deadline() (time.Time, bool) {
	return b.until, true
}

// The reported deadline is the earlier of the parent's and the bound's, as
// WithTimeout reports it.
func TestBoundReportsTheEarlierDeadline(t *testing.T) {
	h := newHarness(t)
	w := newWaits(h)
	h.now = renewalNow
	for name, tc := range map[string]struct {
		parent time.Time
		want   time.Time
	}{
		"parent first": {renewalNow.Add(time.Second), renewalNow.Add(time.Second)},
		"bound first":  {renewalNow.Add(time.Hour), renewalNow.Add(time.Minute)},
	} {
		ctx, stop := w.bound(bounds{context.Background(), tc.parent}, time.Minute)
		if until, ok := ctx.Deadline(); !ok || !until.Equal(tc.want) {
			t.Fatal(name, until, ok)
		}
		stop()
	}
}

// An interruptible entry of an ended context takes nothing, even a free gate;
// the other entry always takes it.
func TestEnterOfAnEndedContextTakesNothing(t *testing.T) {
	h := newHarness(t)
	w := newWaits(h)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if w.enter(ctx, &h.effects, true) || mutexHeld(&h.effects) {
		t.Fatal("ended entry took the gate")
	}
	if !w.enter(ctx, &h.effects, false) || !mutexHeld(&h.effects) {
		t.Fatal("blocking entry did not take the gate")
	}
	h.effects.Unlock()
}
