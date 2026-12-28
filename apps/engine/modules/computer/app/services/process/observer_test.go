package process

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// A Start that failed after it was entered leaves a finished record whose
// collector has not settled it yet. A read in that window reaches the engine
// and is refused; after the collector records its uncertainty the same read
// is unknown.
func TestReadBeforeAndAfterCollectorSettlesAFailedStart(t *testing.T) {
	// suspected defect D1: refused before settlement, unknown after; not fixed (R8)
	h := newConnectorHarness(t)
	p := Fixture{Owner: h.slot, Origin: connectorScopeDouble(), Service: h.owned.s,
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
		held.Finish("operation", ledger.Outcome{Failure: engine(started), Settled: false})
	})
	if r := h.l.records["operation"]; r.pending || r.settled || failureOf(t, r.failure).Code != "PROCESS_RESERVATION_UNKNOWN" {
		t.Fatal("record was not finished with the uncertain start", r)
	}
	query := ReadQuery{Slot: h.slot, OperationID: "operation", Request: OutputCommand{Handle: "owned-child"}}
	_, err := h.c.Read(context.Background(), query)
	if f := failureOf(t, err); f.Code != "PROCESS_HANDLE_MISMATCH" || f.Unknown {
		t.Fatal("read before settlement changed", f)
	}
	h.l.With(func(repo.LedgerHeld[*Attempt]) { Edit(p, func(f *Fixture) { f.CollectionErr = uncertain() }) })
	_, err = h.c.Read(context.Background(), query)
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
			h.stage("operation", Fixture{}.Attempt(), false)
			h.l.records["operation"].pending = true
		}, "PROCESS_OUTCOME_UNKNOWN", true},
		"no-engine": {func(h *connectorHarness) {
			h.stage("operation", Fixture{CollectionDone: make(chan struct{})}.Attempt(), true)
		}, "PROCESS_UNAVAILABLE", false},
		"cancel-lost": {func(h *connectorHarness) { h.stage("operation", Fixture{CancelUnknown: true}.Attempt(), true) }, "PROCESS_OUTCOME_UNKNOWN", true},
	} {
		h := newConnectorHarness(t)
		tc.stage(h)
		_, err := h.c.Read(context.Background(), ReadQuery{Slot: h.slot, OperationID: "operation", Request: OutputCommand{Handle: "h"}})
		if f := failureOf(t, err); f.Code != tc.code || f.Unknown != tc.unknown {
			t.Fatal(name, f)
		}
	}
	h := newConnectorHarness(t)
	if _, err := h.c.Read(context.Background(), ReadQuery{Slot: h.slot, OperationID: "bad id"}); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("invalid operation read")
	}
	h.slot.admitFn = func() error { return errors.New("withdrawn") }
	if _, err := h.c.Read(context.Background(), ReadQuery{Slot: h.slot, OperationID: "operation"}); err == nil || err.Error() != "withdrawn" {
		t.Fatal("admission error was not kept", err)
	}
}

type storedDouble struct {
	result *TerminalResult
	err    error
	loads  []mutation.Identity
}

func (s *storedDouble) LoadProcessTerminal(_ context.Context, id mutation.Identity) (*TerminalResult, error) {
	s.loads = append(s.loads, id)
	return s.result, s.err
}

func TestColdReadClassifiesTheStoredResult(t *testing.T) {
	h := newConnectorHarness(t)
	leased, err := h.c.Lease(context.Background(), LeaseQuery{Slot: h.slot})
	if err != nil {
		t.Fatal(err)
	}
	query := ColdQuery{Lease: leased.Lease, OperationID: "operation", Request: OutputCommand{Handle: "h"}}
	if _, err := h.c.Cold(context.Background(), query); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("cold read without an observer")
	}
	h.d.Observe = func(Seal) (ObservationWorkspace, error) { return nil, errors.New("replaced") }
	if _, err := NewConnector(h.d).Cold(context.Background(), query); failureOf(t, err).Code != "PROCESS_HANDLE_MISMATCH" {
		t.Fatal("cold read without stored results")
	}
	stored := &storedDouble{}
	h.d.Results = stored
	if _, err := NewConnector(h.d).Cold(context.Background(), query); failureOf(t, err).Code != "PROCESS_RESULT_UNAVAILABLE" {
		t.Fatal("absent stored result")
	}
	stored.err = errors.New("disk")
	if f := failureOf(t, func() error { _, err := NewConnector(h.d).Cold(context.Background(), query); return err }()); f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
		t.Fatal("unreadable stored result")
	}
	if len(stored.loads) != 2 || stored.loads[0] != (mutation.Identity{Scope: mutation.ScopeConnector, OperationID: "operation", OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}) {
		t.Fatal("stored lookup crossed its identity", stored.loads)
	}
	// Any original owner beats cold disk bytes.
	h.stage("operation", Fixture{}.Attempt(), true)
	if f := failureOf(t, func() error { _, err := NewConnector(h.d).Cold(context.Background(), query); return err }()); f.Code != "PROCESS_OUTCOME_UNKNOWN" || len(stored.loads) != 2 {
		t.Fatal("cold read passed a retained owner")
	}
}

func TestARestedRecordIsReadFromTheJournal(t *testing.T) {
	h := newConnectorHarness(t)
	stored := &storedDouble{}
	h.d.Results = stored
	h.d.Observe = func(Seal) (ObservationWorkspace, error) { return nil, errors.New("unused") }
	h.l.records["operation"] = &recordDouble{settled: true, rested: true}
	c := NewConnector(h.d)
	_, err := c.Read(context.Background(), ReadQuery{Slot: h.slot, OperationID: "operation", Request: OutputCommand{Handle: "h"}})
	if f := failureOf(t, err); f.Code != "PROCESS_RESULT_UNAVAILABLE" || len(stored.loads) != 1 {
		t.Fatal("the journal was not asked", f, stored.loads)
	}
	// A read that held the original while its record left memory stays good;
	// another owner in its place does not.
	read := &guard{c: c, operation: "operation", original: Fixture{}.Attempt()}
	current := func() (err error) {
		h.l.With(func(held repo.LedgerHeld[*Attempt]) { _, err = read.current(held) })
		return err
	}
	if err := current(); err != nil {
		t.Fatal("resting broke a read", err)
	}
	h.stage("operation", Fixture{}.Attempt(), true)
	if f := failureOf(t, current()); f.Code != "PROCESS_OUTCOME_UNKNOWN" {
		t.Fatal("another owner passed", f)
	}
}

func TestObservedMapsAnEmptyReadAsUnknown(t *testing.T) {
	if _, err := observed(nil, nil); failureOf(t, err).Code != "PROCESS_OBSERVATION_UNKNOWN" {
		t.Fatal("empty read")
	}
	out, err := observed(&OutputResult{State: Running, Observation: Observation{Root: RootRunning, GroupCleanup: CleanupPending, DescendantCleanup: CleanupPending}}, nil)
	if err != nil || out.Response.State != Running {
		t.Fatal("read result lost")
	}
}

// Facts that do not allow the state keep the refusal the caller always had.
func TestObservedRefusesFactsThatContradictTheState(t *testing.T) {
	code := 0
	running := Observation{Root: RootRunning, GroupCleanup: CleanupPending, DescendantCleanup: CleanupPending}
	waited := running
	waited.Waited = true
	ended := Observation{Supervisor: SupervisorExited, Root: RootExited, Waited: true, ExitCode: &code, OutputDrained: true,
		GroupCleanup: CleanupConfirmed, DescendantCleanup: CleanupUnverified}
	for name, out := range map[string]OutputResult{
		"waited while running":         {State: Running, Observation: waited},
		"terminal while running":       {State: Terminal, Observation: running},
		"running after the end":        {State: Running, Observation: ended},
		"terminal without the proof":   {State: Terminal, Observation: ended},
		"unknown over a contradiction": {State: Unknown, Observation: waited},
	} {
		result, err := observed(&out, nil)
		if f := failureOf(t, err); result != nil || f.Code != "PROCESS_OUTCOME_UNKNOWN" || !f.Unknown {
			t.Error(name, result, f)
		}
	}
	if _, err := observed(&OutputResult{State: Exited, Observation: ended}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestObserverOperationsBindTheOriginalChildOnce(t *testing.T) {
	f := newOwnedFixture(t, nil, nil, true)
	connected, read := connectorReadSelectionDouble(f.clock, f.lease.execution)
	out, err := f.s.ConnectorObserver(context.Background(), ConnectorObserverQuery{Current: connected, Workspace: workspaceFixture(f.s, read)})
	if err != nil || out == nil || out.Observer == nil {
		t.Fatal("connector observer not bound", err)
	}
	ordinary := readAuthority(f.clock, f.lease.execution)
	bound, err := f.s.Observer(context.Background(), ObserverQuery{Current: ordinary, Workspace: workspaceFixture(f.s, ordinary)})
	if err != nil || bound == nil || bound.Observer == nil {
		t.Fatal("observer not bound", err)
	}
	if out, err := f.s.Observer(context.Background(), ObserverQuery{}); out != nil || err == nil {
		t.Fatal("observer bound without a selection", err)
	}
	if out, err := f.s.ConnectorObserver(context.Background(), ConnectorObserverQuery{}); out != nil || err == nil {
		t.Fatal("connector observer bound without a selection", err)
	}
}

type observedFake struct {
	ObservationWorkspace
	original ObservedWorkspace
}

func TestObserverOpensOverTheSealsWorkspace(t *testing.T) {
	refusal := errors.New("unobservable")
	observe := ObserveOver(func(original ObservedWorkspace) (*observedFake, error) {
		return &observedFake{original: original}, refusal
	})
	out, err := observe(Seal{WorkspaceID: "work", Root: "/work", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}})
	got := out.(*observedFake).original
	if err != refusal || got.WorkspaceID != "work" || got.Root != "/work" || got.RootIdentity != (authority.RootIdentity{Device: "1", Inode: "2"}) {
		t.Fatal(got, err)
	}
}
