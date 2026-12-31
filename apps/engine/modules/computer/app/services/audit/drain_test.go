package audit

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestDrainEndsTheWorkThenBeginsTheStopThenFlushes(t *testing.T) {
	s, store, _ := composed(t)
	l, _ := lasting(s)
	turned := false
	l.runner = &runner{cancel: func() {}, first: make(chan struct{}, 1), asked: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(l.runner.done)
		<-l.runner.asked
		turned = len(phases(store)) == 0
	}()
	if got, err := l.Flush(t.Context(), FlushCommand{Writer: writer}); err != nil || !got.Saved || phases(store) != nil {
		t.Fatal(got, err, phases(store))
	}
	if got, err := l.Drain(t.Context(), FlushCommand{Writer: writer}); err != nil || *got != (DrainResult{Saved: true, Drained: true}) || !turned {
		t.Fatal(got, err, turned)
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
	l.runner = &runner{cancel: func() { close(cancelled) }, first: make(chan struct{}, 1), asked: make(chan struct{}), done: make(chan struct{})}
	answered := make(chan *DrainResult)
	go func() {
		got, _ := l.Drain(t.Context(), FlushCommand{Writer: writer})
		answered <- got
	}()
	expire(t, timers, drainBound, 1)
	if got := <-answered; got == nil || !got.Saved || got.Drained {
		t.Fatal(got)
	}
	<-cancelled
}

func TestCloseAndStoppedAreBoundedOverAStuckWrite(t *testing.T) {
	s, store, _ := composed(t)
	blocked := sticking(store)
	defer close(blocked.release)
	s.Repository = blocked
	l, timers := lasting(s)
	go func() { _, _ = l.Drain(context.Background(), FlushCommand{Writer: writer}) }()
	<-blocked.entered
	for bound, wait := range map[time.Duration]func(){
		joinBound:    l.Close,
		stoppedBound: func() { l.Stopped(true) },
	} {
		over := make(chan struct{})
		go func() { wait(); close(over) }()
		n := 1
		if bound == drainBound {
			// Drain waited as long for the background work.
			n = 2
		}
		expire(t, timers, bound, n)
		<-over
	}
	if _, err := l.Snapshot(t.Context(), SnapshotQuery{}); !errors.Is(err, errBusy) {
		t.Fatal("a closed log began a call", err)
	}
}

// A desktop that ends without its closing flush leaves no later turn: what a
// batch lost reaches the disk as the backend closes.
func TestACloseWithoutAFlushStoresWhatABatchLost(t *testing.T) {
	s, store, _ := composed(t)
	l, _ := lasting(s)
	if out, err := l.Append(t.Context(), AppendCommand{Writer: writer, Items: []audit.Item{{Event: []byte(`{}`)}}}); err != nil || out.Entries[0] != audit.AppendRefused {
		t.Fatal(out, err)
	}
	if store.counters[store.Writer()].DroppedEntries != 0 {
		t.Fatal("stored while the writer may still be given up")
	}
	l.Close()
	l.Stopped(true)
	if got := store.counters[store.Writer()].DroppedEntries; got != 1 {
		t.Fatal(got)
	}
}
