package updater

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// Effective never extends the original absolute bound, ends with the original
// context's cancellation, and reports the bound even when a timer lags.
func TestEffectiveKeepsTheOriginalBoundAndCancellation(t *testing.T) {
	until := time.Now().Add(time.Hour)
	parent, cancelParent := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancelParent()
	ctx, cancel := Clock{}.Effective(parent, context.Background(), until)
	if d, ok := ctx.Deadline(); !ok || d.After(until) {
		t.Fatal("deadline extends the original bound", d)
	}
	if ctx.Err() != nil {
		t.Fatal(ctx.Err())
	}
	cancel()
	if ctx.Err() == nil {
		t.Fatal("cancel did not end the context")
	}

	original, cancelOriginal := context.WithCancelCause(context.Background())
	ctx, cancel = Clock{}.Effective(context.Background(), original, until)
	defer cancel()
	cause := errors.New("private")
	cancelOriginal(cause)
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("original cancellation not propagated")
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal(ctx.Err())
	}

	// A bound already behind the clock is reported at once.
	late := bounded{context.Background(), context.Background(), time.Now().Add(-time.Millisecond)}
	if !errors.Is(late.Err(), context.DeadlineExceeded) {
		t.Fatal("a lagging bound was not reported", late.Err())
	}
}

func TestSleepEndsWithTheContext(t *testing.T) {
	if err := (Clock{}).Sleep(context.Background(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if err := (Clock{}).Sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) || time.Since(start) > time.Second {
		t.Fatal("sleep outlived its context", err)
	}
	if now := (Clock{}).Now(); now.IsZero() {
		t.Fatal("zero wall time")
	}
}

// The installed updater reads one wall time in milliseconds, and stopping one
// of its timers returns at once and leaves nothing to fire.
func TestUpdateClockAndTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start, ok := Clock{}.Milliseconds()
		if !ok || start != time.Now().UnixMilli() {
			t.Fatal(start, ok)
		}
		time.Sleep(1500 * time.Millisecond)
		if now, ok := (Clock{}).Milliseconds(); !ok || now != start+1500 {
			t.Fatal(now, ok)
		}
		fired, stop := Clock{}.Timer(time.Second)
		if !stop() {
			t.Fatal("a running timer was not stopped")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		select {
		case <-fired:
			t.Fatal("a stopped timer fired")
		default:
		}
		fired, stop = Clock{}.Timer(time.Second)
		defer stop()
		time.Sleep(time.Second)
		synctest.Wait()
		select {
		case <-fired:
		default:
			t.Fatal("the timer did not fire")
		}
	})
}

// Every gate is a fresh private one.
func TestGatesAreFreshAndPrivate(t *testing.T) {
	a, b := Gates{}.Gate(), Gates{}.Gate()
	if a == nil || b == nil || a == b {
		t.Fatal("gates shared or missing")
	}
	a.Lock()
	locked := make(chan struct{})
	go func() { b.Lock(); close(locked); b.Unlock() }()
	select {
	case <-locked:
	case <-time.After(2 * time.Second):
		t.Fatal("a second gate waited on the first")
	}
	a.Unlock()
}
