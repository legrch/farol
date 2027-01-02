package operations

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/verdict"
)

// pending and observed are the two rows of one operation of the engine's own.
var (
	pending = audit.Own{
		Source:  "You",
		Kind:    "connection.stop",
		Outcome: verdict.OutcomePending,
		Lifecycle: &audit.Lifecycle{
			ID:    "00000000-0000-4000-8000-000000000001",
			Phase: "started",
		},
	}
	observed = audit.Own{
		Source:  "You",
		Kind:    "connection.stop",
		Outcome: "unknown",
		Code:    "CONNECTOR_STOP_UNCONFIRMED",
		Lifecycle: &audit.Lifecycle{
			ID:    "00000000-0000-4000-8000-000000000001",
			Phase: "observed",
		},
	}
)

// A row that cannot be written is left out, and the caller is told nothing.
func TestAFullDiskIsNotTheCallersAffair(t *testing.T) {
	s, store, _ := composed(t)
	rows, _ := lasting(s)
	store.full = true
	rows.Write(context.Background(), pending)
	rows.Write(context.Background(), observed)
	if len(store.entries) != 0 {
		t.Fatal(store.entries)
	}
}

// A row that cannot be written is left out, and the check is told nothing.
func TestAFullDiskIsNotTheChecksAffair(t *testing.T) {
	s, store, _ := composed(t)
	rows, _ := lasting(s)
	store.full = true
	rows.Write(context.Background(), audit.CodexRefusal("message", "CODEX_HOST_MESSAGE_UNAVAILABLE", 0))
	if len(store.entries) != 0 {
		t.Fatal(store.entries)
	}
}

// The disk does not answer: the stop goes on after a short wait, its second row
// has no turn and is counted, and the first is written once when the disk does.
func TestADiskThatDoesNotAnswerHoldsNoStopBack(t *testing.T) {
	_, store, now := composed(t)
	blocked := sticking(store)
	rows, timers := lasting(logged(blocked, now))
	passed := func(n int, own audit.Own) {
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); rows.Write(context.Background(), own) }()
		expire(t, timers, rowBound, n)
		<-done
	}
	passed(1, pending)
	passed(2, observed)
	close(blocked.release)
	rows.calls.join(context.Background())
	if owed := store.counters[store.WriterName()]; len(store.entries) != 1 || store.entries[0].Outcome != "pending" || !owed.Empty() {
		t.Fatalf("%+v %+v", store.entries, owed)
	}
	rows.Stopped(true)
	if owed := store.counters[store.WriterName()]; owed.DroppedEntries != 1 || owed.UnrecordedUncertainEntries != 1 || owed.WriteFailures != 0 {
		t.Fatalf("%+v", owed)
	}
	rows.Write(context.Background(), pending)
	rows.Write(context.Background(), observed)
	if len(store.entries) != 3 {
		t.Fatal("the rows after it have a turn again", len(store.entries))
	}
}

// Another call of the log is late: a row is not begun behind it.
func TestARowBehindALateCallIsCounted(t *testing.T) {
	s, store, _ := composed(t)
	rows, _ := lasting(s)
	rows.calls.late = 1
	rows.Write(context.Background(), pending)
	rows.calls.late = 0
	if len(rows.turn) != 0 || len(store.entries) != 0 || rows.calls.owed().DroppedEntries != 1 || !rows.calls.owed().Empty() {
		t.Fatal(len(rows.turn), store.entries)
	}
}

// Each row is dated by the capability's clock.
func TestARowIsDatedWhenItIsWritten(t *testing.T) {
	s, store, _ := composed(t)
	rows, _ := lasting(s)
	rows.Now = func() time.Time { return start.Add(time.Second) }
	rows.Write(context.Background(), pending)
	if len(store.entries) != 1 || store.entries[0].At != start.Add(time.Second).UnixMilli() {
		t.Fatalf("%+v", store.entries)
	}
}
