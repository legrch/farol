package process

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// A Start that failed after it was entered leaves a finished record whose
// collector has not settled it yet. A read in that window reaches the engine
// and is refused; after the collector records its uncertainty the same read
// is unknown.
func TestReadBeforeAndAfterCollectorSettlesAFailedStart(t *testing.T) {
	// suspected defect D1: refused before settlement, unknown after; not fixed (R8)
	h := newConnectorHarness(t)
	p := staged{Owner: h.slot, Origin: connectorScopeDouble(), Service: h.owned.s,
		Workspace: workspaceFixture(h.owned.s, h.owned.lease.execution), CollectionDone: make(chan struct{})}.Attempt()
	h.l.records["operation"] = &recordDouble{attempt: p, pending: true}
	// The engine's Dispatch is entered and its reservation ACK is lost.
	h.owned.r.err = errors.New("lost reservation ACK")
	_, started := h.owned.s.Dispatch(context.Background(), DispatchCommand{OperationID: "operation"})
	if f := failureOf(t, started); f.Code != "PROCESS_RESERVATION_UNKNOWN" || !f.Unknown || h.owned.r.calls != 1 {
		t.Fatal("start did not end uncertain", f)
	}
	// Finish the record as Start does: the mapped failure, never settled.
	h.l.With(func(held repo.LedgerHeld[*Attempt]) {
		held.Finish("operation", ledger.Outcome{Failure: processdomain.Refused(started), Settled: false})
	})
	if r := h.l.records["operation"]; r.pending || r.settled || failureOf(t, r.failure).Code != "PROCESS_RESERVATION_UNKNOWN" {
		t.Fatal("record was not finished with the uncertain start", r)
	}
	query := ReadQuery{OperationID: "operation", Request: OutputCommand{Handle: "owned-child"}}
	_, err := For(h.c, h.slot, nil).Read(context.Background(), query)
	if f := failureOf(t, err); f.Code != "PROCESS_HANDLE_MISMATCH" || f.Unknown {
		t.Fatal("read before settlement changed", f)
	}
	h.l.With(func(repo.LedgerHeld[*Attempt]) { editAttempt(p, func(f *staged) { f.CollectionErr = uncertain() }) })
	_, err = For(h.c, h.slot, nil).Read(context.Background(), query)
	if f := failureOf(t, err); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
		t.Fatal("read after settlement changed", f)
	}
}

func TestReadRefusesBeforeReachingTheEngine(t *testing.T) {
	for name, tc := range map[string]struct {
		stage   func(h *connectorHarness)
		code    string
		unknown bool
	}{
		"other-kind": {func(h *connectorHarness) { h.stage("operation", nil, true) }, "PROCESS_HANDLE_MISMATCH", false},
		"pending": {func(h *connectorHarness) {
			h.stage("operation", staged{}.Attempt(), false)
			h.l.records["operation"].pending = true
		}, "PROCESS_OUTCOME_UNKNOWN", true},
		"no-engine": {func(h *connectorHarness) {
			h.stage("operation", staged{CollectionDone: make(chan struct{})}.Attempt(), true)
		}, "PROCESS_UNAVAILABLE", false},
		"cancel-lost": {func(h *connectorHarness) { h.stage("operation", staged{CancelUnknown: true}.Attempt(), true) }, "PROCESS_OUTCOME_UNKNOWN", true},
	} {
		h := newConnectorHarness(t)
		tc.stage(h)
		_, err := For(h.c, h.slot, nil).Read(context.Background(), ReadQuery{OperationID: "operation", Request: OutputCommand{Handle: "h"}})
		if f := failureOf(t, err); f.Code != tc.code || f.Unknown != tc.unknown {
			t.Fatal(name, f)
		}
	}
	h := newConnectorHarness(t)
	if _, err := For(h.c, h.slot, nil).Read(context.Background(), ReadQuery{OperationID: "bad id"}); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("invalid operation read")
	}
	h.slot.admitFn = func() error { return errors.New("withdrawn") }
	if _, err := For(h.c, h.slot, nil).Read(context.Background(), ReadQuery{OperationID: "operation"}); err == nil || err.Error() != "withdrawn" {
		t.Fatal("admission error was not kept", err)
	}
}

func TestARestedRecordIsReadFromTheJournal(t *testing.T) {
	h := newConnectorHarness(t)
	stored := &storedDouble{}
	h.d.Journal = stored
	h.d.Observe = func(processdomain.Seal) (client.ObservationWorkspace, error) { return nil, errors.New("unused") }
	h.l.records["operation"] = &recordDouble{settled: true, rested: true}
	c := NewConnector(h.d)
	_, err := For(c, h.slot, nil).Read(context.Background(), ReadQuery{OperationID: "operation", Request: OutputCommand{Handle: "h"}})
	if f := failureOf(t, err); f.Code != "PROCESS_RESULT_UNAVAILABLE" || len(stored.loads) != 1 {
		t.Fatal("the journal was not asked", f, stored.loads)
	}
	// A read that held the original while its record left memory stays good;
	// another owner in its place does not.
	read := &guard{c: c, operation: "operation", original: staged{}.Attempt()}
	current := func() (err error) {
		h.l.With(func(held repo.LedgerHeld[*Attempt]) { _, err = read.current(held) })
		return err
	}
	if err := current(); err != nil {
		t.Fatal("resting broke a read", err)
	}
	h.stage("operation", staged{}.Attempt(), true)
	if f := failureOf(t, current()); f.Code != "PROCESS_OUTCOME_UNKNOWN" {
		t.Fatal("another owner passed", f)
	}
}
