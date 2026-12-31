package audit

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// A row that cannot be written is left out, and the caller is told nothing.
func TestAFullDiskIsNotTheCallersAffair(t *testing.T) {
	rows, store, _ := logged()
	store.full = true
	rows.Begin(context.Background(), stop)(context.Background(), capability.ConnectorEnd{})
	rows.Sampled(context.Background(), capability.ConnectorSample{Runtime: "a", State: capability.SampleFailed})
	if len(store.entries) != 0 {
		t.Fatal(store.entries)
	}
}

// The disk does not answer: the stop goes on after a short wait, its second row
// has no turn and is counted, and the first is written once when the disk does.
func TestADiskThatDoesNotAnswerHoldsNoStopBack(t *testing.T) {
	rows, store, _, timers := bounded()
	store.held = make(chan struct{})
	passed := func(n int, tell func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); tell() }()
		expire(t, timers, rowBound, n)
		<-done
	}
	var ended func(context.Context, capability.ConnectorEnd)
	passed(1, func() { ended = rows.Begin(context.Background(), stop) })
	passed(2, func() {
		ended(context.Background(), capability.ConnectorEnd{Code: "CONNECTOR_STOP_UNCONFIRMED", Lost: true})
	})
	close(store.held)
	rows.log.calls.join(context.Background())
	if len(store.entries) != 1 || store.entries[0].Outcome != "pending" || !store.own.Empty() {
		t.Fatalf("%+v %+v", store.entries, store.own)
	}
	rows.log.Stopped(true)
	if store.own.DroppedEntries != 1 || store.own.UnrecordedUncertainEntries != 1 || store.own.WriteFailures != 0 {
		t.Fatalf("%+v", store.own)
	}
	ended = rows.Begin(context.Background(), stop)
	ended(context.Background(), capability.ConnectorEnd{})
	if len(store.entries) != 3 {
		t.Fatal("the rows after it have a turn again", len(store.entries))
	}
}

// Another call of the log is late: a row is not begun behind it.
func TestARowBehindALateCallIsCounted(t *testing.T) {
	rows, store, _, _ := bounded()
	rows.log.calls.late = 1
	rows.Begin(context.Background(), stop)
	rows.log.calls.late = 0
	if len(rows.turn) != 0 || len(store.entries) != 0 || rows.log.calls.owed().DroppedEntries != 1 || !rows.log.calls.owed().Empty() {
		t.Fatal(len(rows.turn), store.entries)
	}
}
