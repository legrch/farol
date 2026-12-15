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
	if !stopTimer() {
		t.Fatal("first timer Stop reported false")
	}
	if stopTimer() {
		t.Fatal("second timer Stop reported true")
	}
	stopTicker()
	if !f.Stopped(0) || !f.Stopped(1) {
		t.Fatal("Stop not recorded")
	}
	if f.Fire(0, at) {
		t.Fatal("Fire after Stop delivered")
	}
}
