package process

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	processcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Every producer below is an in-memory boundary double. These tests do NOT
// spawn native children or qualify a sandbox, journal, provider or supervisor.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

type execution struct {
	binding             authority.Binding
	deadline            time.Time
	p                   authority.Participant
	a                   authority.Approval
	inCallback, revoked bool
	count               int
	rawError            error
	after               func()
}

func (e *execution) Binding() authority.Binding { return e.binding }

func (e *execution) Deadline() time.Time { return e.deadline }

func (e *execution) WithSnapshot(_ context.Context, _ string, inspect func(port.AccessSnapshot) error) error {
	if e.rawError != nil {
		return e.rawError
	}
	e.inCallback = true
	defer func() { e.inCallback = false }()
	times := 1
	if e.count != 0 {
		times = e.count
	}
	var err error
	for i := 0; i < times; i++ {
		if e.revoked {
			err = inspect(port.AccessSnapshot{})
			continue
		}
		p, a := e.p.Clone(), e.a.Clone()
		err = inspect(port.AccessSnapshot{Participant: &p, Approval: &a})
	}
	if e.after != nil {
		e.after()
	}
	return err
}

type reservation struct {
	e       *execution
	status  repo.ReservationStatus
	calls   int
	before  func()
	corrupt bool
	err     error
}

func (r *reservation) Reserve(_ context.Context, intent processdomain.Intent) (*repo.ProcessReceipt, error) {
	if r.e.inCallback {
		panic("journal under authority gate")
	}
	r.calls++
	if r.before != nil {
		r.before()
	}
	if r.err != nil {
		return nil, r.err
	}
	if r.corrupt {
		intent.OperationID = "different"
	}
	return &repo.ProcessReceipt{Status: r.status, Intent: intent}, nil
}

// Paged output, clocks, authority and physical roots are explicit doubles.
// No process, native filesystem, persistence or provider qualification here.
type terminalChildDouble struct {
	stdout, stderr []byte
	reads, cancels int
	pageBytes      int
	running        bool
	mutate         func(int, *processdomain.Observation)
}

func (*terminalChildDouble) Handle() string { return "owned-child" }

func (c *terminalChildDouble) Cancel(context.Context) (*client.CancelReceipt, error) {
	c.cancels++
	return nil, &processdomain.NativeFailure{Unknown: true}
}

func (c *terminalChildDouble) Read(_ context.Context, w client.Window) (*processdomain.Observation, error) {
	c.reads++
	limit := c.pageBytes
	if limit == 0 {
		limit = windowBytes
	}
	window := func(data []byte, offset uint64) []byte {
		if offset > uint64(len(data)) {
			return nil
		}
		end := min(offset+uint64(limit), uint64(len(data)))
		return data[offset:end]
	}
	code := 4
	out := &processdomain.Observation{Handle: c.Handle(), Root: processdomain.RootExited, Waited: true, ExitCode: &code,
		GroupCleanup: processdomain.CleanupConfirmed, DescendantCleanup: processdomain.CleanupConfirmed, OutputDrained: true,
		Stdout: window(c.stdout, w.StdoutOffset), Stderr: window(c.stderr, w.StderrOffset),
		StdoutOffset: w.StdoutOffset, StderrOffset: w.StderrOffset, StdoutBytes: uint64(len(c.stdout)), StderrBytes: uint64(len(c.stderr))}
	out.StdoutNext, out.StderrNext = w.StdoutOffset+uint64(len(out.Stdout)), w.StderrOffset+uint64(len(out.Stderr))
	if c.running {
		out.Root, out.Waited, out.ExitCode = processdomain.RootRunning, false, nil
		out.GroupCleanup, out.DescendantCleanup, out.OutputDrained = processdomain.CleanupPending, processdomain.CleanupPending, false
	}
	if c.mutate != nil {
		c.mutate(c.reads, out)
	}
	return out, nil
}

// All children, completions, authorities and outputs are in-memory doubles.
// These tests qualify no OS child, filesystem, provider or stored publication.
type ownedCompletionDouble struct {
	*terminalChildDouble
	handle       string
	waits        atomic.Int32
	wait         func(context.Context) error
	beforeRead   func()
	beforeCancel func()
	readError    error
	nilRead      bool
	cancelStatus processdomain.CancelStatus
	gate         *sync.Mutex
}

func (c *ownedCompletionDouble) Handle() string { return c.handle }

func (c *ownedCompletionDouble) outsideGate() {
	if !c.gate.TryLock() {
		panic("owned lifecycle call under app gate")
	}
	c.gate.Unlock()
}

func (c *ownedCompletionDouble) WaitForCompletion(ctx context.Context) error {
	c.outsideGate()
	c.waits.Add(1)
	if c.wait != nil {
		return c.wait(ctx)
	}
	return nil
}

func (c *ownedCompletionDouble) Read(ctx context.Context, w client.Window) (*processdomain.Observation, error) {
	c.outsideGate()
	if c.beforeRead != nil {
		c.beforeRead()
	}
	if c.readError != nil || c.nilRead {
		c.reads++
		return nil, c.readError
	}
	return c.terminalChildDouble.Read(ctx, w)
}

func (c *ownedCompletionDouble) Cancel(context.Context) (*client.CancelReceipt, error) {
	c.outsideGate()
	c.cancels++
	if c.beforeCancel != nil {
		c.beforeCancel()
	}
	return &client.CancelReceipt{Handle: c.handle, Status: c.cancelStatus}, nil
}

type ownedLaunchDouble struct {
	seal  processdomain.Seal
	child client.Child
	calls int
	after func()
}

// MatchesPolicy finds the policy of every snapshot unchanged.
func (*ownedLaunchDouble) MatchesPolicy(port.AccessSnapshot) bool { return true }

func (p *ownedLaunchDouble) Seal() processdomain.Seal { return p.seal }

func (p *ownedLaunchDouble) Spawn(ctx context.Context, r client.Spawn) (client.Child, error) {
	if err := r.Check(ctx); err != nil {
		return nil, err
	}
	p.calls++
	if p.after != nil {
		p.after()
	}
	return p.child, nil
}

type ownedExecutionDouble struct {
	*execution
	accesses int
	closed   bool
}

func (e *ownedExecutionDouble) Binding() authority.Binding {
	e.accesses++
	return e.execution.Binding()
}

func (e *ownedExecutionDouble) Deadline() time.Time {
	e.accesses++
	return e.execution.Deadline()
}

func (e *ownedExecutionDouble) WithSnapshot(ctx context.Context, p string, inspect func(port.AccessSnapshot) error) error {
	e.accesses++
	if e.closed {
		return &processdomain.Failure{Code: "PROCESS_ADMISSION_UNAVAILABLE"}
	}
	return e.execution.WithSnapshot(ctx, p, inspect)
}

type observedWorkspace struct {
	value  *client.ObservedWorkspace
	e      *execution
	calls  int
	err    error
	before func()
}

func (w *observedWorkspace) ObserveWorkspace(context.Context) (*client.ObservedWorkspace, error) {
	if w.e.inCallback {
		panic("physical workspace IO under authority gate")
	}
	w.calls++
	if w.before != nil {
		w.before()
	}
	if w.err != nil || w.value == nil {
		return nil, w.err
	}
	copy := *w.value
	return &copy, nil
}

const windowBytes = processdomain.WindowBytes

type ownedFixture struct {
	s      capability.Process
	child  *ownedCompletionDouble
	launch *ownedLaunchDouble
	lease  *ownedExecutionDouble
	clock  *clock
	r      *reservation
	gate   *sync.Mutex
}

// engineDouble is the engine of one command over the given gate and clock.
func engineDouble(gate *sync.Mutex, timing *clock) capability.ProcessEngine {
	return processcap.New(processcap.Dependencies{Gate: func() processcap.Gate {
		if gate != nil {
			return gate
		}
		return &sync.Mutex{}
	}, Clock: func() port.Clock { return timing }})
}

func newOwnedFixture(t *testing.T, stdout, stderr []byte, startChild bool) ownedFixture {
	t.Helper()
	now := time.UnixMilli(1900000000000)
	timing := &clock{now}
	binding := authority.Binding{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7}, ParticipantID: "participant", TurnID: "turn"}
	policy := authority.Policy{Workspaces: []authority.Scope{{WorkspaceID: "code", Root: "/workspace/code", Mode: authority.Subtree, Access: authority.ReadAccess}}, Capabilities: []authority.Capability{authority.Shell}, Commands: authority.WorkspaceCommands, Network: authority.NoNetwork, ExpiresAt: now.Add(12 * time.Hour)}
	participant := authority.Participant{ParticipantID: "participant", Role: authority.Main, MutationOwnership: authority.NoOwnership, Grant: authority.Grant{Identity: binding.Identity, AuthorityID: "authority", ComputerID: "computer", ComputerGeneration: 4, Policy: policy}}
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 4, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "code", Root: "/workspace/code", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}, ShellVerified: true}}, Capabilities: []authority.Capability{authority.Shell}, Commands: authority.WorkspaceCommands, Network: authority.NoNetwork, ExpiresAt: now.Add(12 * time.Hour)}
	e := &execution{binding: binding, deadline: now.Add(15 * time.Second), p: participant, a: approval}
	r := &reservation{e: e, status: repo.Reserved}
	gate := &sync.Mutex{}
	child := &ownedCompletionDouble{terminalChildDouble: &terminalChildDouble{stdout: stdout, stderr: stderr},
		handle: "owned-child", gate: gate, cancelStatus: processdomain.CancelStatusRequested}
	launch := &ownedLaunchDouble{seal: processdomain.Seal{Digest: strings.Repeat("a", 64), WorkspaceID: "code", Root: "/workspace/code", Cwd: "/workspace/code", RootIdentity: approval.Workspaces[0].RootIdentity}, child: child}
	f := ownedFixture{child: child, launch: launch, lease: &ownedExecutionDouble{execution: e}, clock: timing, r: r, gate: gate}
	f.open(t)
	if startChild {
		start(t, f.s)
	}
	return f
}

// open captures the command of the fixture's launch as it is now.
func (f *ownedFixture) open(t *testing.T) {
	t.Helper()
	s, err := engineDouble(f.gate, f.clock).Open(capability.ProcessStart{OperationID: "operation", Scope: connectorScopeDouble(), Lease: f.lease, Prepared: f.launch, Reservations: f.r})
	if err != nil {
		t.Fatal(err)
	}
	f.s = s
}

func start(t *testing.T, s capability.Process) {
	t.Helper()
	out, err := s.Dispatch(context.Background())
	if err != nil || out != "owned-child" {
		t.Fatalf("start: %v %v", out, err)
	}
}

func completeOwned(t *testing.T, f ownedFixture) {
	t.Helper()
	if err := f.s.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func workspaceFixture(seal processdomain.Seal, e *execution) *observedWorkspace {
	return &observedWorkspace{value: &client.ObservedWorkspace{WorkspaceID: seal.WorkspaceID, Root: seal.Root, RootIdentity: seal.RootIdentity}, e: e}
}

func connectorScopeDouble() processdomain.ConnectorScope {
	return processdomain.ConnectorScope{ConnectionID: "configured", Host: connector.Host{ProfileID: "profile", BackendGeneration: "backend", BuildID: "build", RuntimeID: "runtime", LaunchDigest: strings.Repeat("b", 64), ConnectorGeneration: 2},
		OwnerID: "owner", ComputerID: "computer", CallID: "original-call", ComputerGeneration: 4, Generation: 7}
}

// Pure coherent-owner and child fixtures only: no native filesystem, process,
// provider, journal, package or production route is exercised here.
func readAuthority(c *clock, original *execution) *execution {
	p, a := original.p.Clone(), original.a.Clone()
	p.Grant.Capabilities = []authority.Capability{authority.Read}
	p.Grant.Commands = authority.NoCommands
	p.Grant.ExpiresAt = c.now.Add(authority.OrdinaryExecutionLifetime)
	a.Capabilities = []authority.Capability{authority.Read}
	a.Commands = authority.NoCommands
	a.Workspaces[0].ShellVerified = false
	return &execution{binding: original.binding, deadline: p.Grant.ExpiresAt, p: p, a: a}
}

func unknown(t *testing.T, err error) {
	t.Helper()
	var failure *processdomain.Failure
	if !errors.As(err, &failure) || !failure.Unknown {
		t.Fatalf("not classified unknown: %v", err)
	}
}

func fullGrant(e *execution) {
	e.p.MutationOwnership = authority.TaskOwnership
	e.p.Grant.Commands, e.a.Commands = authority.FullCommands, authority.FullCommands
	e.p.Grant.Network, e.a.Network = authority.ApprovedNetwork, authority.ApprovedNetwork
	e.p.Grant.Capabilities, e.a.Capabilities = []authority.Capability{authority.Shell}, []authority.Capability{authority.Shell}
	e.p.Grant.Workspaces, e.a.Workspaces = nil, nil
}

type storedDouble struct {
	journalDouble
	result *processdomain.Completion
	err    error
	loads  []mutation.Identity
}

func (s *storedDouble) LoadProcessTerminal(_ context.Context, id mutation.Identity) (*processdomain.Completion, error) {
	s.loads = append(s.loads, id)
	return s.result, s.err
}

// measured stands for the adapter's codec where only an ordinary size matters.
type measured struct{}

func (measured) Size(details processdomain.AuditDetails) (int, error) {
	encoded, err := json.Marshal(details)
	return len(encoded), err
}

// ledgerDouble is one root's operation ledger for process attempts: one
// gate, a record per operation and the ledger state.
type ledgerDouble struct {
	gate    sync.Mutex
	held    atomic.Bool
	state   ledger.State
	records map[string]*recordDouble
	claims  []string
	claim   error
}

type recordDouble struct {
	attempt          *Attempt
	pending, settled bool
	failure          error
	rested           bool
}

func newLedgerDouble() *ledgerDouble { return &ledgerDouble{records: map[string]*recordDouble{}} }

func (l *ledgerDouble) Admit(_ context.Context, a repo.LedgerAdmission[*Attempt]) (ledger.Refusal, error) {
	refusal := ledger.Admitted
	l.With(func(held repo.LedgerHeld[*Attempt]) {
		if refusal = a.Decide(held); refusal == ledger.Admitted {
			l.records[a.OperationID] = &recordDouble{attempt: a.Attempt, pending: true}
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
	l.held.Store(true)
	defer func() { l.held.Store(false); l.gate.Unlock() }()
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

func (h ledgerHeld) Fail(id string, err error) { h.l.records[id].failure = err }

func (h ledgerHeld) Settle(id string, settled bool) { h.l.records[id].settled = settled }

func (h ledgerHeld) State() *ledger.State { return &h.l.state }

func (h ledgerHeld) Len() int { return len(h.l.records) }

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
	connection string
	commands   authority.Commands
	id         int
	host       connector.Host
	ready      bool
	lease      capability.Execution
	stale      *bool
	admitFn    func() error
}

func (s slotDouble) ConnectionID() string {
	if s.connection != "" {
		return s.connection
	}
	return "configured"
}
func (s slotDouble) Background(lease capability.Execution) capability.Execution { return lease }

func (s slotDouble) Host() connector.Host { return s.host }

func (s slotDouble) Publication() wire.Publication {
	return wire.Publication{Generation: "4"}
}

func (s slotDouble) Execution() wire.Execution {
	return wire.Execution{Generation: "7", ParticipantID: "participant"}
}

func (s slotDouble) Binding() wire.Binding { return wire.Binding{} }

func (s slotDouble) Commands() authority.Commands { return s.commands }
func (s slotDouble) Sealed() authority.Approval   { return authority.Approval{Commands: s.commands} }

func (s slotDouble) Routed() bool { return s.ready }

func (s slotDouble) Ready() bool { return s.ready }

func (s slotDouble) Admit(context.Context, authority.Capability) (capability.Execution, error) {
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
type journalDouble struct{ reservation repo.ProcessReservation }

func (j *journalDouble) ConnectorProcessReservation(processdomain.ConnectorScope) (repo.ProcessReservation, error) {
	if j.reservation == nil {
		return nil, errors.New("no reservation")
	}
	return j.reservation, nil
}

func (j *journalDouble) PublishProcessTerminal(context.Context, processdomain.Completion) (string, error) {
	return "", errors.New("no publication")
}

func (j *journalDouble) LoadProcessTerminal(context.Context, mutation.Identity) (*processdomain.Completion, error) {
	return nil, nil
}

func (j *journalDouble) LoadProcessOutput(context.Context, mutation.Identity, string, []processdomain.OutputChunk) ([][]byte, error) {
	return nil, errors.New("no such output")
}

type connectorHarness struct {
	l     *ledgerDouble
	c     *Service
	d     Dependencies
	slot  *slotDouble
	owned ownedFixture
}

func newConnectorHarness(t *testing.T) *connectorHarness {
	t.Helper()
	owned := newOwnedFixture(t, nil, nil, false)
	l := newLedgerDouble()
	d := Dependencies{Codec: measured{}, Ledger: l, Journal: &journalDouble{}, Claim: func(id string) error { l.claims = append(l.claims, id); return l.claim },
		OwnerID: "owner", ComputerID: "computer", ProfileID: "profile", Clock: owned.clock, Timers: timersDouble{},
		Engine: engineDouble(nil, owned.clock), Lifetime: context.Background(), Slots: make(chan struct{}, 2), Valid: identifier}
	return &connectorHarness{l: l, c: New(d), d: d, owned: owned,
		slot: &slotDouble{id: 1, host: connectorScopeDouble().Host, ready: true, lease: readAuthority(owned.clock, owned.lease.execution)}}
}

// stage inserts a finished record of operation with attempt p.
func (h *connectorHarness) stage(operation string, p *Attempt, settled bool) {
	h.l.With(func(repo.LedgerHeld[*Attempt]) {
		h.l.records[operation] = &recordDouble{attempt: p, settled: settled}
	})
}

// inspect reads p under the ledger gate, as a release may be writing it.
func (h *connectorHarness) inspect(p *Attempt) staged {
	var out staged
	h.l.With(func(repo.LedgerHeld[*Attempt]) { out = inspectAttempt(p) })
	return out
}

func failureOf(t *testing.T, err error) *processdomain.Failure {
	t.Helper()
	var failure *processdomain.Failure
	if !errors.As(err, &failure) {
		t.Fatalf("not a process failure: %v", err)
	}
	return failure
}

func TestConnectorWithoutPortsRefusesEveryOperation(t *testing.T) {
	c := New(Dependencies{Valid: identifier})
	ctx := context.Background()
	slot := &slotDouble{ready: true, host: connectorScopeDouble().Host}
	if _, err := For(c, slot, selection(nil, nil, nil)).ForStart(confirmed).Start(ctx, StartCommand{OperationID: "op", CallID: "call", Input: processdomain.ShellInput{WorkspaceID: "code", RelativeCwd: "."}}); failureOf(t, err).Code != "PROCESS_INPUT_INVALID" {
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
	lease, err := For(h.c, h.slot, nil).lease(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.d.Observe = func(processdomain.Seal) (client.ObservationWorkspace, error) { return nil, errors.New("unused") }
	h.d.Journal = nil
	c := New(h.d)
	if c.ready() {
		t.Fatal("ready without a journal")
	}
	handle := "h"
	selected := func(context.Context, capability.Execution, processdomain.ShellInput) (client.Prepared, client.ObservationWorkspace, error) {
		return nil, nil, nil
	}
	p := staged{CollectionDone: make(chan struct{})}.Attempt()
	for name, tc := range map[string]struct {
		call func() error
		code string
	}{
		"start": {func() error {
			_, err := For(c, h.slot, selected).ForStart(confirmed).Start(ctx, named(h, "op"))
			return err
		}, "PROCESS_INPUT_INVALID"},
		"read": {func() error {
			_, err := For(c, h.slot, nil).Read(ctx, ReadQuery{OperationID: "op", Handle: handle})
			return err
		}, "PROCESS_UNAVAILABLE"},
		"cold": {func() error {
			_, err := c.cold(ctx, lease, ReadQuery{OperationID: "op", Handle: handle})
			return err
		}, "PROCESS_INPUT_INVALID"},
		"cancel": {func() error {
			_, err := For(c, h.slot, nil).Cancel(ctx, CancelCommand{CancelOperationID: "c", OperationID: "op", Handle: "h"})
			return err
		}, "PROCESS_INPUT_INVALID"},
		"retain": {func() error {
			return p.retain(ctx, c, "op")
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
	if _, err := c.Drain(bounded, DrainCommand{}); err == nil {
		t.Fatal("a running command was drained", err)
	}
}
