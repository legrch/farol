package clock

import (
	"testing"
	"time"
)

func TestSystemNow(t *testing.T) {
	before := time.Now()
	got := System{}.Now()
	after := time.Now()
	if got.Before(before) || got.After(after) {
		t.Fatalf("Now() = %v, want within [%v, %v]", got, before, after)
	}
	if got.Location() != time.Local {
		t.Fatalf("Now() location = %v, want the local zone as time.Now returns", got.Location())
	}
}

func TestSystemTimerFires(t *testing.T) {
	ch, stop := System{}.Timer(time.Millisecond)
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timer did not fire")
	}
	if stop() {
		t.Fatal("Stop after firing reported true")
	}
}

func TestSystemTimerStopBeforeFire(t *testing.T) {
	ch, stop := System{}.Timer(time.Hour)
	if !stop() {
		t.Fatal("Stop before firing reported false")
	}
	select {
	case <-ch:
		t.Fatal("stopped timer fired")
	case <-time.After(20 * time.Millisecond):
	}
}

func TestSystemTickerTicksAndStops(t *testing.T) {
	ch, stop := System{}.Ticker(time.Millisecond)
	for i := 0; i < 2; i++ {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal("ticker did not tick")
		}
	}
	stop()
}
