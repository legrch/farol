package operations

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestCloseAndStoppedAreBoundedOverAStuckWrite(t *testing.T) {
	_, store, now := composed(t)
	blocked := sticking(store)
	defer close(blocked.release)
	l, timers := lasting(logged(blocked, now))
	go func() { _, _, _ = l.Drain(context.Background(), writer, nil) }()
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
	if _, err := l.Snapshot(t.Context(), "", "", ""); !errors.Is(err, errBusy) {
		t.Fatal("a closed log began a call", err)
	}
}

// A desktop that ends without its closing flush leaves no later turn: what a
// batch lost reaches the disk as the backend closes.
func TestACloseWithoutAFlushStoresWhatABatchLost(t *testing.T) {
	s, store, _ := composed(t)
	l, _ := lasting(s)
	if out, _, err := l.Append(t.Context(), writer, []audit.Item{{Event: []byte(`{}`)}}, nil); err != nil || out[0] != audit.AppendRefused {
		t.Fatal(out, err)
	}
	if store.counters[store.WriterName()].DroppedEntries != 0 {
		t.Fatal("stored while the writer may still be given up")
	}
	l.Close()
	l.Stopped(true)
	if got := store.counters[store.WriterName()].DroppedEntries; got != 1 {
		t.Fatal(got)
	}
}
