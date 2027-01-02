package operations

import (
	"slices"
	"testing"
)

func TestDrainEndsTheWorkThenBeginsTheStopThenFlushes(t *testing.T) {
	s, store, _ := composed(t)
	l, _ := lasting(s)
	turned := false
	l.runner = &runner{
		cancel: func() {},
		first:  make(chan struct{}, 1),
		asked:  make(chan struct{}),
		done:   make(chan struct{}),
	}
	go func() {
		defer close(l.runner.done)
		<-l.runner.asked
		turned = len(phases(store)) == 0
	}()
	if saved, err := l.Flush(t.Context(), writer, nil); err != nil || !saved || phases(store) != nil {
		t.Fatal(saved, err, phases(store))
	}
	if saved, drained, err := l.Drain(t.Context(), writer, nil); err != nil || !saved || !drained || !turned {
		t.Fatal(saved, drained, err, turned)
	}
	l.Close()
	l.Stopped(true)
	l.Stopped(false)
	if got := phases(store); !slices.Equal(got, []string{"hub.stop started pending", "hub.stop observed done"}) {
		t.Fatal(got)
	}
}

func TestDrainWaitsOnlyShortlyForTheTurn(t *testing.T) {
	s, _, _ := composed(t)
	l, timers := lasting(s)
	cancelled := make(chan struct{})
	l.runner = &runner{
		cancel: func() { close(cancelled) },
		first:  make(chan struct{}, 1),
		asked:  make(chan struct{}),
		done:   make(chan struct{}),
	}
	answered := make(chan [2]bool)
	go func() {
		saved, drained, _ := l.Drain(t.Context(), writer, nil)
		answered <- [2]bool{saved, drained}
	}()
	expire(t, timers, drainBound, 1)
	if got := <-answered; got != [2]bool{true, false} {
		t.Fatal(got)
	}
	<-cancelled
}
