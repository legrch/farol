package process

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// ledgerDouble is one root's operation ledger for process attempts: one
// gate, a record per operation and the ledger state.
type ledgerDouble struct {
	gate    sync.Mutex
	held    bool
	state   ledger.State
	scratch bool
	records map[string]*recordDouble
	claims  []string
	claim   error
}

type recordDouble struct {
	attempt          *Attempt
	pending, settled bool
	failure          error
	owner            *ledger.RunToken
	rested           bool
}

func newLedgerDouble() *ledgerDouble { return &ledgerDouble{records: map[string]*recordDouble{}} }

func (l *ledgerDouble) Admit(_ context.Context, a repo.LedgerAdmission[*Attempt]) (ledger.Refusal, error) {
	refusal := ledger.Admitted
	l.With(func(held repo.LedgerHeld[*Attempt]) {
		if refusal = a.Decide(held); refusal == ledger.Admitted {
			l.records[a.OperationID] = &recordDouble{attempt: a.Attempt, pending: true, owner: a.Owner}
		}
	})
	if refusal != ledger.Admitted {
		return refusal, nil
	}
	l.claims = append(l.claims, a.OperationID)
	return ledger.Admitted, l.claim
}

func (l *ledgerDouble) With(fn func(repo.LedgerHeld[*Attempt])) {
	l.gate.Lock()
	l.held = true
	defer func() { l.held = false; l.gate.Unlock() }()
	fn(ledgerHeld{l})
}

type ledgerHeld struct{ l *ledgerDouble }

func (h ledgerHeld) Attempt(id string) (*Attempt, bool) {
	r := h.l.records[id]
	if r == nil {
		return nil, false
	}
	return r.attempt, true
}
func (h ledgerHeld) Entry(id string) ledger.Entry {
	r := h.l.records[id]
	if r == nil {
		return ledger.Entry{Missing: true}
	}
	entry := ledger.Entry{Phase: ledger.PhaseOf(r.pending, r.settled), Earlier: r.rested, Rested: r.rested}
	if r.attempt != nil {
		p := r.attempt.Process()
		entry.Process = &p
	}
	return entry
}
func (h ledgerHeld) Failure(id string) error { return h.l.records[id].failure }
func (h ledgerHeld) Finish(id string, o ledger.Outcome) {
	r := h.l.records[id]
	r.failure, r.pending, r.settled = o.Failure, false, o.Settled
}
func (h ledgerHeld) Fail(id string, err error)      { h.l.records[id].failure = err }
func (h ledgerHeld) Settle(id string, settled bool) { h.l.records[id].settled = settled }
func (h ledgerHeld) State() *ledger.State           { return &h.l.state }
func (h ledgerHeld) ScratchPending() bool           { return h.l.scratch }
func (h ledgerHeld) Len() int                       { return len(h.l.records) }
func (h ledgerHeld) Records() func(func(string, ledger.Entry, *ledger.RunToken) bool) {
	return func(yield func(string, ledger.Entry, *ledger.RunToken) bool) {
		for id, r := range h.l.records {
			if !yield(id, h.Entry(id), r.owner) {
				return
			}
		}
	}
}
func (h ledgerHeld) Attempts() func(func(string, *Attempt) bool) {
	return func(yield func(string, *Attempt) bool) {
		for id, r := range h.l.records {
			if r.attempt != nil && !yield(id, r.attempt) {
				return
			}
		}
	}
}
func (h ledgerHeld) Entries() ledger.Entries {
	return func(yield func(ledger.Entry) bool) {
		for id := range h.l.records {
			if !yield(h.Entry(id)) {
				return
			}
		}
	}
}

// slotDouble is one live slot; equal values are the same incarnation.
type slotDouble struct {
	id      int
	host    connector.Host
	ready   bool
	lease   Execution
	stale   *bool
	admitFn func() error
}

func (s slotDouble) Host() connector.Host { return s.host }
func (s slotDouble) Publication() connector.Publication {
	return connector.Publication{Generation: "4"}
}
func (s slotDouble) Execution() connector.Execution { return connector.Execution{Generation: "7"} }
func (s slotDouble) Binding() connector.Binding     { return connector.Binding{} }
func (s slotDouble) Sealed() authority.Approval     { return authority.Approval{} }
func (s slotDouble) Routed() bool                   { return s.ready }
func (s slotDouble) Ready() bool                    { return s.ready }
func (s slotDouble) Admit(context.Context, authority.Capability) (Execution, error) {
	if s.admitFn != nil {
		if err := s.admitFn(); err != nil {
			return nil, err
		}
	}
	return s.lease, nil
}
func (s slotDouble) Current(_ context.Context, inspect func(bool) error) error {
	return inspect(s.stale == nil || !*s.stale)
}

// timersDouble never fires.
type timersDouble struct{}

func (timersDouble) Timer(time.Duration) (<-chan time.Time, func() bool) {
	return make(chan time.Time), func() bool { return true }
}
func (timersDouble) Ticker(time.Duration) (<-chan time.Time, func()) {
	return make(chan time.Time), func() {}
}

// journalDouble is a working journal that holds nothing: it reserves only with
// the reservation it was given, and publishes nothing.
type journalDouble struct{ reservation Reservation }

func (j *journalDouble) ConnectorProcessReservation(ConnectorReservationScope) (Reservation, error) {
	if j.reservation == nil {
		return nil, errors.New("no reservation")
	}
	return j.reservation, nil
}
func (j *journalDouble) PublishProcessTerminal(context.Context, TerminalResult) (string, error) {
	return "", errors.New("no publication")
}
func (j *journalDouble) LoadProcessTerminal(context.Context, mutation.Identity) (*TerminalResult, error) {
	return nil, nil
}
func (j *journalDouble) LoadProcessOutput(context.Context, mutation.Identity, string, []OutputChunk) ([][]byte, error) {
	return nil, errors.New("no such output")
}

type connectorHarness struct {
	l     *ledgerDouble
	c     *Connector
	d     ConnectorDependencies
	slot  *slotDouble
	owned ownedFixture
}

func newConnectorHarness(t *testing.T) *connectorHarness {
	t.Helper()
	owned := newOwnedFixture(t, nil, nil, false)
	l := newLedgerDouble()
	d := ConnectorDependencies{Codec: measured{}, Ledger: l, Journal: &journalDouble{}, Claim: func(id string) error { l.claims = append(l.claims, id); return l.claim },
		OwnerID: "owner", ComputerID: "computer", ProfileID: "profile", Clock: owned.clock, Timers: timersDouble{},
		Gate: func() Gate { return &sync.Mutex{} }, Lifetime: context.Background(), Slots: make(chan struct{}, 2), Valid: identifier}
	return &connectorHarness{l: l, c: NewConnector(d), d: d, owned: owned,
		slot: &slotDouble{id: 1, host: connectorScopeDouble().Host, ready: true, lease: readAuthority(owned.clock, owned.lease.execution)}}
}

// stage inserts a finished record of operation with attempt p.
func (h *connectorHarness) stage(operation string, p *Attempt, settled bool) {
	h.l.With(func(repo.LedgerHeld[*Attempt]) {
		h.l.records[operation] = &recordDouble{attempt: p, settled: settled}
	})
}

// inspect reads p under the ledger gate, as a release may be writing it.
func (h *connectorHarness) inspect(p *Attempt) Fixture {
	var out Fixture
	h.l.With(func(repo.LedgerHeld[*Attempt]) { out = Inspect(p) })
	return out
}

func failureOf(t *testing.T, err error) *Failure {
	t.Helper()
	var failure *Failure
	if !errors.As(err, &failure) {
		t.Fatalf("not a process failure: %v", err)
	}
	return failure
}

func TestBoundaryKeepsOnlyClosedFailures(t *testing.T) {
	denied := authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	local := &Failure{Code: "PROCESS_HANDLE_MISMATCH"}
	if Boundary(local) != error(local) || Boundary(denied) != error(denied) {
		t.Fatal("closed failure was replaced")
	}
	for _, err := range []error{errors.New("raw /private"), authority.Fail("lower_case", "x"), nil} {
		if f := failureOf(t, Boundary(err)); f.Code != "PROCESS_UNAVAILABLE" || !f.Unknown {
			t.Fatal("open error became a closed failure", err)
		}
	}
	if f := failureOf(t, engine(denied)); f.Code != "AUTHORITY_EXPIRED" || f.Unknown {
		t.Fatal("engine authority refusal lost its code or became unknown")
	}
}

func TestValidCodeIsUpperSnakeWithinBound(t *testing.T) {
	long := make([]byte, 121)
	for i := range long {
		long[i] = 'A'
	}
	for value, want := range map[string]bool{"PROCESS_X1": true, "A": true, "": false, "1A": false, "_A": false, "a": false, string(long): false, string(long[:120]): true} {
		if ValidCode(value) != want {
			t.Fatal("code validity changed", value)
		}
	}
}

func TestAttemptProcessIsQualifiedRetainedState(t *testing.T) {
	open, closed := make(chan struct{}), make(chan struct{})
	close(closed)
	for name, tc := range map[string]struct {
		f             Fixture
		unknown, busy bool
	}{
		"no-collector":      {Fixture{}, true, false},
		"collecting":        {Fixture{CollectionDone: open}, false, true},
		"collected":         {Fixture{CollectionDone: closed}, false, false},
		"cancelling":        {Fixture{CollectionDone: closed, Cancelling: true}, false, true},
		"capturing":         {Fixture{CollectionDone: closed, Capturing: true}, false, true},
		"cancel-unknown":    {Fixture{CollectionDone: closed, CancelUnknown: true}, true, false},
		"collection-failed": {Fixture{CollectionDone: closed, CollectionErr: errors.New("lost")}, true, false},
		"lost-ack":          {Fixture{CollectionDone: closed, PublishAttempted: true}, true, false},
		"acknowledged":      {Fixture{CollectionDone: closed, PublishAttempted: true, Publication: "digest"}, false, false},
	} {
		if got := tc.f.Attempt().Process(); got.Unknown != tc.unknown || got.Busy != tc.busy {
			t.Fatal(name, got)
		}
	}
}

func TestConnectorWithoutPortsRefusesEveryOperation(t *testing.T) {
	c := NewConnector(ConnectorDependencies{Valid: identifier})
	ctx := context.Background()
	slot := &slotDouble{ready: true, host: connectorScopeDouble().Host}
	if _, err := For(c, slot, nil).Start(ctx, StartCommand{OperationID: "op", CallID: "call", Select: func(context.Context, Execution) (Prepared, ObservationWorkspace, error) { return nil, nil, nil }}); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("start without ports")
	}
	if _, err := For(c, slot, nil).Read(ctx, ReadQuery{OperationID: "op"}); failureOf(t, err).Code != "PROCESS_UNAVAILABLE" {
		t.Fatal("read without ports")
	}
	if _, err := For(c, slot, nil).Cancel(ctx, CancelCommand{CancelOperationID: "c", OperationID: "op", Handle: "h"}); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
		t.Fatal("cancel without ports")
	}
	if out, err := c.Drain(ctx, DrainCommand{}); err != nil || out == nil {
		t.Fatal("drain without a ledger has nothing to do")
	}
}

// Without its journal a connector refuses as one without a ledger does, and a
// drain still counts the attempts the ledger holds.
func TestConnectorWithoutAJournalRefusesEveryOperation(t *testing.T) {
	h := newConnectorHarness(t)
	ctx := context.Background()
	leased, err := For(h.c, h.slot, nil).Lease(ctx, LeaseQuery{})
	if err != nil {
		t.Fatal(err)
	}
	h.d.Observe = func(Seal) (ObservationWorkspace, error) { return nil, errors.New("unused") }
	h.d.Journal = nil
	c := NewConnector(h.d)
	if c.ready() {
		t.Fatal("ready without a journal")
	}
	request := OutputCommand{Handle: "h"}
	selected := func(context.Context, Execution) (Prepared, ObservationWorkspace, error) { return nil, nil, nil }
	p := Fixture{CollectionDone: make(chan struct{})}.Attempt()
	for name, tc := range map[string]struct {
		call func() error
		code string
	}{
		"start": {func() error {
			_, err := For(c, h.slot, nil).Start(ctx, StartCommand{OperationID: "op", CallID: "call", Select: selected})
			return err
		}, "PROCESS_INPUT_INVALID"},
		"read": {func() error {
			_, err := For(c, h.slot, nil).Read(ctx, ReadQuery{OperationID: "op", Request: request})
			return err
		}, "PROCESS_UNAVAILABLE"},
		"cold": {func() error {
			_, err := c.Cold(ctx, ColdQuery{Lease: leased.Lease, OperationID: "op", Request: request})
			return err
		}, "PROCESS_INPUT_INVALID"},
		"cancel": {func() error {
			_, err := For(c, h.slot, nil).Cancel(ctx, CancelCommand{CancelOperationID: "c", OperationID: "op", Handle: "h"})
			return err
		}, "PROCESS_INPUT_INVALID"},
		"retain": {func() error {
			_, err := c.Retain(ctx, RetainCommand{OperationID: "op", Attempt: p})
			return err
		}, "PROCESS_UNAVAILABLE"},
	} {
		if f := failureOf(t, tc.call()); f.Code != tc.code || f.Unknown {
			t.Error(name, f)
		}
	}
	if len(h.l.claims) != 0 || len(h.l.records) != 0 {
		t.Fatal("a refused operation was recorded", h.l.claims)
	}
	h.stage("op", p, false)
	bounded, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	if _, err := c.Drain(bounded, DrainCommand{}); err == nil || commandsEnded(t, ctx, c, false) {
		t.Fatal("a running command was drained", err)
	}
}

// The staging facts an attempt reports are its retained state, read as is.
func TestAttemptProcessStagingFacts(t *testing.T) {
	done := make(chan struct{})
	result := &TerminalResult{Intent: Intent{Seal: Seal{Write: true}}, Observation: Observation{GroupCleanup: CleanupConfirmed, DescendantCleanup: CleanupUnverified}}
	got := Fixture{Result: result, Publication: "durable", CollectionDone: done, CancelUnknown: true, CollectionErr: errors.New("lost")}.Attempt().Process()
	if !got.Result || got.Service || !got.Published || !got.CollectionFailed || !got.CancelUnknown || !got.GroupConfirmed || got.DescendantConfirmed || !got.Write || got.Collection != (<-chan struct{})(done) || !got.Unknown {
		t.Fatal("staging facts misread", got)
	}
	got = Fixture{}.Attempt().Process()
	if got.Result || got.Published || got.GroupConfirmed || got.Write || got.Collection != nil || !got.Unknown {
		t.Fatal("empty attempt reported facts", got)
	}
}

func TestSelectShellAnswersInProcessTerms(t *testing.T) {
	foreign := errors.New("foreign")
	terms := func(err error) error {
		if err != foreign {
			t.Fatal("refusal", err)
		}
		return &Failure{Code: "SHELL_LAUNCH_METADATA_INVALID"}
	}
	if SelectShell(nil, terms) != nil {
		t.Fatal("no producer selected a shell")
	}
	selected := SelectShell(func(context.Context, capability.Execution, process.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		return nil, nil, foreign
	}, terms)
	_, _, err := selected(context.Background(), nil, process.ShellInput{})
	var failure *Failure
	if !errors.As(err, &failure) || failure.Code != "SHELL_LAUNCH_METADATA_INVALID" {
		t.Fatal("producer refusal", err)
	}
}
