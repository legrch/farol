package audit

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/pkg/fake"
)

// disk keeps what was appended, or refuses it.
type disk struct {
	repo.Audit
	entries []audit.Entry
	full    bool
	ids     int
	// held keeps an append waiting while it is not nil.
	held chan struct{}
	own  audit.Counters
}

func (d *disk) NewID() string {
	d.ids++
	return "00000000-0000-4000-8000-" + strconv.Itoa(200000000000+d.ids)
}

func (d *disk) Append(entries []audit.Entry) error {
	if d.held != nil {
		<-d.held
	}
	if d.full {
		return errors.New("full")
	}
	d.entries = append(d.entries, entries...)
	return nil
}
func (d *disk) Prune() error          { return nil }
func (d *disk) Labels() []audit.Label { return nil }
func (d *disk) Writer() string        { return "writer" }
func (d *disk) SaveCounters(_ string, own audit.Counters) error {
	d.own = own
	return nil
}

type ticking struct{ now time.Time }

func (c *ticking) Now() time.Time { return c.now }

func logged() (*Connectors, *disk, *ticking) {
	rows, store, clock, _ := bounded()
	return rows, store, clock
}

// bounded is logged with the timers of the lifetime, which a test fires.
func bounded() (*Connectors, *disk, *ticking, *fake.Timers) {
	store, clock := &disk{}, &ticking{time.UnixMilli(1_792_670_400_000)}
	log := New(Dependencies{Repository: store, Clock: clock, Limits: audit.Kept,
		Generation: "generation", Gate: &sync.Mutex{}})
	next := 0
	l, timers := lasting(log)
	return NewConnectors(l, &sync.Mutex{}, func() string {
		next++
		return "00000000-0000-4000-8000-" + strconv.Itoa(100000000000+next)
	}, clock.Now), store, clock, timers
}

var stop = capability.ConnectorOperation{Kind: capability.LogStop, Source: capability.LogOwner}

func TestAnOperationHasAPendingRowAndOneObservedRow(t *testing.T) {
	rows, store, clock := logged()
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	ended := rows.Begin(gone, stop)
	clock.now = clock.now.Add(1500 * time.Millisecond)
	ended(gone, capability.ConnectorEnd{})
	ended(gone, capability.ConnectorEnd{Code: "CONNECTOR_STOP_UNCONFIRMED"})
	if len(store.entries) != 2 {
		t.Fatal(len(store.entries))
	}
	begun, observed := store.entries[0], store.entries[1]
	if begun.Outcome != "pending" || *begun.DurationMs != 0 || begun.Code != nil || begun.Lifecycle.Phase != "started" {
		t.Fatalf("%+v", begun)
	}
	if observed.Outcome != "done" || *observed.DurationMs != 1500 || observed.Code != nil ||
		observed.Lifecycle.Phase != "observed" || observed.Lifecycle.ID != begun.Lifecycle.ID || observed.ID == begun.ID {
		t.Fatalf("%+v", observed)
	}
}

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

func TestOnlyAChangeOfHealthIsARow(t *testing.T) {
	rows, store, _ := logged()
	for _, sample := range []string{"a healthy", "a failed", "a failed", "a ", "b healthy", "b unknown"} {
		rows.Sampled(context.Background(), capability.ConnectorSample{Runtime: sample[:1], State: sample[2:]})
	}
	if len(store.entries) != 2 || *store.entries[0].Code != "CONNECTION_HEALTH_FAILED" ||
		*store.entries[1].Code != "OPERATION_OUTCOME_UNKNOWN" || store.entries[0].Lifecycle != nil {
		t.Fatalf("%+v", store.entries)
	}
}
