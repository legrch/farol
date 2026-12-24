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
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// disk keeps what was appended, or refuses it.
type disk struct {
	repo.Audit
	entries []audit.Entry
	full    bool
	ids     int
}

func (d *disk) NewID() string {
	d.ids++
	return "00000000-0000-4000-8000-" + strconv.Itoa(200000000000+d.ids)
}

func (d *disk) Append(entries []audit.Entry) error {
	if d.full {
		return errors.New("full")
	}
	d.entries = append(d.entries, entries...)
	return nil
}
func (d *disk) Prune() error                              { return nil }
func (d *disk) Labels() []audit.Label                     { return nil }
func (d *disk) Writer() string                            { return "writer" }
func (d *disk) SaveCounters(string, audit.Counters) error { return nil }

type ticking struct{ now time.Time }

func (c *ticking) Now() time.Time { return c.now }

func logged() (*Connector, *disk, *ticking) {
	store, clock := &disk{}, &ticking{time.UnixMilli(1_792_670_400_000)}
	log := app.New(app.Dependencies{Repository: store, Clock: clock, Limits: audit.Kept,
		Generation: "generation", Gate: &sync.Mutex{}})
	next := 0
	return NewConnector(log, func() string {
		next++
		return "00000000-0000-4000-8000-" + strconv.Itoa(100000000000+next)
	}, clock.Now), store, clock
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
