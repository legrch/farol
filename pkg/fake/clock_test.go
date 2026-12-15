package fake

import (
	"testing"
	"time"
)

func TestClockNow(t *testing.T) {
	at := time.Date(2026, 11, 13, 12, 30, 0, 7, time.UTC)
	c := Clock{At: at}
	for i := 0; i < 3; i++ {
		if got := c.Now(); !got.Equal(at) {
			t.Fatalf("Now() = %v, want %v", got, at)
		}
	}
	if got := (Clock{}).Now(); !got.IsZero() {
		t.Fatalf("zero Clock Now() = %v, want the zero time", got)
	}
}

func TestTimersFireAndRecord(t *testing.T) {
	var f Timers
	tc, stopTimer := f.Timer(time.Minute)
	kc, stopTicker := f.Ticker(time.Second)
	if got := f.Durations(); len(got) != 2 || got[0] != time.Minute || got[1] != time.Second {
		t.Fatalf("Durations() = %v", got)
	}
	at := time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC)
	if !f.Fire(0, at) {
		t.Fatal("Fire(0) not delivered")
	}
	select {
	case got := <-tc:
		if !got.Equal(at) {
			t.Fatalf("timer got %v, want %v", got, at)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timer not delivered")
	}
	if !f.Fire(1, at) {
		t.Fatal("Fire(1) not delivered")
	}
	select {
	case <-kc:
	case <-time.After(5 * time.Second):
		t.Fatal("ticker not delivered")
	}
	if f.Fire(5, at) || f.Fire(-1, at) {
		t.Fatal("out-of-range Fire reported delivery")
	}
	if f.Stopped(0) || f.Stopped(1) {
		t.Fatal("entries reported stopped before Stop")
	}
	if f.Fire(0, at) {
		t.Fatal("a Timer fired twice")
	}
	if !f.Fire(1, at) {
		t.Fatal("a Ticker did not fire again")
	}
	select {
	case <-kc:
	default:
		t.Fatal("second tick not delivered")
	}
	if stopTimer() {
		t.Fatal("Stop of a fired timer reported true, unlike time.Timer")
	}
	fresh, stopFresh := f.Timer(time.Hour)
	if !stopFresh() {
		t.Fatal("first Stop of an unfired timer reported false")
	}
	if stopFresh() {
		t.Fatal("second Stop reported true")
	}
	select {
	case <-fresh:
		t.Fatal("stopped timer delivered")
	default:
	}
	stopTicker()
	if !f.Stopped(0) || !f.Stopped(1) {
		t.Fatal("Stop not recorded")
	}
	if f.Fire(0, at) {
		t.Fatal("Fire after Stop delivered")
	}
}

func TestTimersStopWithdrawsUnreadEvent(t *testing.T) {
	var f Timers
	at := time.Date(2026, 12, 15, 1, 2, 3, 0, time.UTC)
	tc, stopTimer := f.Timer(time.Hour)
	kc, stopTicker := f.Ticker(time.Hour)
	if !f.Fire(0, at) || !f.Fire(1, at) {
		t.Fatal("Fire not delivered")
	}
	if !stopTimer() {
		t.Fatal("Stop of a fired but unread timer reported false")
	}
	stopTicker()
	select {
	case <-tc:
		t.Fatal("timer readable after Stop")
	default:
	}
	select {
	case <-kc:
		t.Fatal("ticker readable after Stop")
	default:
	}
	if f.Fire(1, at) {
		t.Fatal("stopped ticker fired")
	}
	if stopTimer() {
		t.Fatal("second Stop reported true")
	}
}

func TestTimersFireStoppedFreshTimer(t *testing.T) {
	var f Timers
	_, stop := f.Timer(time.Hour)
	if !stop() {
		t.Fatal("Stop before firing reported false")
	}
	if f.Fire(0, time.Time{}) {
		t.Fatal("Fire of a stopped timer reported delivery")
	}
}

func TestTickerRejectsNonPositivePeriod(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("Ticker(%v) did not panic", d)
				}
			}()
			var f Timers
			f.Ticker(d)
		}()
	}
}
