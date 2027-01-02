// Package commandfixture is the in-memory doubles that the tests of the
// connector's commands share: the capability that owns their attempts and the
// use cases over it. Every producer is a boundary double. Nothing here spawns a
// native child or qualifies a sandbox, journal, provider or supervisor.
package commandfixture

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	processcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/process"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Attempt is an attempt of the ledger double's kind.
type Attempt interface {
	comparable
	Process() ledger.Process
}

type Clock struct {
	At time.Time
}

func (c *Clock) Now() time.Time { return c.At }

type Execution struct {
	Bound      authority.Binding
	Until      time.Time
	P          authority.Participant
	A          authority.Approval
	InCallback bool
	Revoked    bool
	Count      int
	RawError   error
	After      func()
}

func (e *Execution) Binding() authority.Binding { return e.Bound }

func (e *Execution) Deadline() time.Time { return e.Until }

func (e *Execution) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	inspect := params.Inspect

	if e.RawError != nil {
		return e.RawError
	}
	e.InCallback = true
	defer func() { e.InCallback = false }()
	times := 1
	if e.Count != 0 {
		times = e.Count
	}
	var err error
	for i := 0; i < times; i++ {
		if e.Revoked {
			err = inspect(authority.Snapshot{})
			continue
		}
		p, a := e.P.Clone(), e.A.Clone()
		err = inspect(authority.Snapshot{
			Participant: &p,
			Approval:    &a,
		})
	}
	if e.After != nil {
		e.After()
	}
	return err
}

type Reservation struct {
	E       *Execution
	Status  repoport.ReservationStatus
	Calls   int
	Before  func()
	Corrupt bool
	Err     error
}

func (r *Reservation) ReserveProcess(_ context.Context, intent process.Intent) (*repoport.ProcessReceipt, error) {
	if r.E.InCallback {
		panic("journal under authority gate")
	}
	r.Calls++
	if r.Before != nil {
		r.Before()
	}
	if r.Err != nil {
		return nil, r.Err
	}
	if r.Corrupt {
		intent.OperationID = "different"
	}
	return &repoport.ProcessReceipt{
		Status: r.Status,
		Intent: intent,
	}, nil
}

// Paged output, clocks, authority and physical roots are explicit doubles.
// No process, native filesystem, persistence or provider qualification here.
type TerminalChild struct {
	Stdout    []byte
	Stderr    []byte
	Reads     int
	Cancels   int
	PageBytes int
	Running   bool
	Mutate    func(int, *process.Observation)
}

func (*TerminalChild) Handle() string { return "owned-child" }

func (c *TerminalChild) Cancel(context.Context) (*clientport.CancelReceipt, error) {
	c.Cancels++
	return nil, &domain.NativeFailure{Unknown: true}
}

func (c *TerminalChild) Read(_ context.Context, w process.Window) (*process.Observation, error) {
	c.Reads++
	limit := c.PageBytes
	if limit == 0 {
		limit = WindowBytes
	}
	window := func(data []byte, offset uint64) []byte {
		if offset > uint64(len(data)) {
			return nil
		}
		end := min(offset+uint64(limit), uint64(len(data)))
		return data[offset:end]
	}
	code := 4
	out := &process.Observation{
		Handle:            c.Handle(),
		Root:              process.RootExited,
		Waited:            true,
		ExitCode:          &code,
		GroupCleanup:      process.CleanupConfirmed,
		DescendantCleanup: process.CleanupConfirmed,
		OutputDrained:     true,
		Stdout:            window(c.Stdout, w.StdoutOffset),
		Stderr:            window(c.Stderr, w.StderrOffset),
		StdoutOffset:      w.StdoutOffset,
		StderrOffset:      w.StderrOffset,
		StdoutBytes:       uint64(len(c.Stdout)),
		StderrBytes:       uint64(len(c.Stderr)),
	}
	out.StdoutNext, out.StderrNext = w.StdoutOffset+uint64(len(out.Stdout)), w.StderrOffset+uint64(len(out.Stderr))
	if c.Running {
		out.Root, out.Waited, out.ExitCode = process.RootRunning, false, nil
		out.GroupCleanup, out.DescendantCleanup, out.OutputDrained = process.CleanupPending, process.CleanupPending, false
	}
	if c.Mutate != nil {
		c.Mutate(c.Reads, out)
	}
	return out, nil
}

// All children, completions, authorities and outputs are in-memory doubles.
// These tests qualify no OS child, filesystem, provider or stored publication.
type CompletionChild struct {
	*TerminalChild
	Name         string
	Waits        atomic.Int32
	Wait         func(context.Context) error
	BeforeRead   func()
	BeforeCancel func()
	ReadError    error
	NilRead      bool
	CancelStatus process.CancelStatus
	Gate         *sync.Mutex
}

func (c *CompletionChild) Handle() string { return c.Name }

func (c *CompletionChild) OutsideGate() {
	if !c.Gate.TryLock() {
		panic("owned lifecycle call under app gate")
	}
	c.Gate.Unlock()
}

func (c *CompletionChild) WaitForCompletion(ctx context.Context) error {
	c.OutsideGate()
	c.Waits.Add(1)
	if c.Wait != nil {
		return c.Wait(ctx)
	}
	return nil
}

func (c *CompletionChild) Read(ctx context.Context, w process.Window) (*process.Observation, error) {
	c.OutsideGate()
	if c.BeforeRead != nil {
		c.BeforeRead()
	}
	if c.ReadError != nil || c.NilRead {
		c.Reads++
		return nil, c.ReadError
	}
	return c.TerminalChild.Read(ctx, w)
}

func (c *CompletionChild) Cancel(context.Context) (*clientport.CancelReceipt, error) {
	c.OutsideGate()
	c.Cancels++
	if c.BeforeCancel != nil {
		c.BeforeCancel()
	}
	return &clientport.CancelReceipt{
		Handle: c.Name,
		Status: c.CancelStatus,
	}, nil
}

type Launch struct {
	Sealed process.Seal
	Child  clientport.Child
	Calls  int
	After  func()
}

// MatchesPolicy finds the policy of every snapshot unchanged.
func (*Launch) MatchesPolicy(authority.Snapshot) bool { return true }

func (p *Launch) Seal() process.Seal { return p.Sealed }

func (p *Launch) Spawn(ctx context.Context, r clientport.Spawn) (clientport.Child, error) {
	if err := r.Check(ctx); err != nil {
		return nil, err
	}
	p.Calls++
	if p.After != nil {
		p.After()
	}
	return p.Child, nil
}

type Lease struct {
	*Execution
	Accesses int
	Closed   bool
}

func (e *Lease) Binding() authority.Binding {
	e.Accesses++
	return e.Execution.Binding()
}

func (e *Lease) Deadline() time.Time {
	e.Accesses++
	return e.Execution.Deadline()
}

func (e *Lease) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	p := params.ParticipantID
	inspect := params.Inspect

	e.Accesses++
	if e.Closed {
		return &domain.ProcessFailure{Code: "PROCESS_ADMISSION_UNAVAILABLE"}
	}
	return e.Execution.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: p,
		Inspect:       inspect,
	})
}

type Workspace struct {
	Value  *clientport.ObservedWorkspace
	E      *Execution
	Calls  int
	Err    error
	Before func()
}

func (w *Workspace) ObserveWorkspace(context.Context) (*clientport.ObservedWorkspace, error) {
	if w.E.InCallback {
		panic("physical workspace IO under authority gate")
	}
	w.Calls++
	if w.Before != nil {
		w.Before()
	}
	if w.Err != nil || w.Value == nil {
		return nil, w.Err
	}
	copy := *w.Value
	return &copy, nil
}

const WindowBytes = process.WindowBytes

type Owned struct {
	S      capabilityport.Process
	Child  *CompletionChild
	Launch *Launch
	Lease  *Lease
	Clock  *Clock
	R      *Reservation
	Gate   *sync.Mutex
}

// engineDouble is the engine of one command over the given gate and clock.
func Engine(lock *sync.Mutex, timing *Clock) capabilityport.ProcessEngine {
	inputs := processInputs{
		lock:   lock,
		timing: timing,
	}
	return processcap.New(processcap.Deps{
		Gate:  inputs,
		Clock: inputs,
	})
}

func NewOwned(t *testing.T, stdout, stderr []byte, startChild bool) Owned {
	t.Helper()
	now := time.UnixMilli(1900000000000)
	timing := &Clock{now}
	binding := authority.Binding{
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 7,
		},
		ParticipantID: "participant",
		TurnID:        "turn",
	}
	policy := authority.Policy{
		Workspaces: []authority.Scope{{
			WorkspaceID: "code",
			Root:        "/workspace/code",
			Mode:        authority.Subtree,
			Access:      authority.ReadAccess,
		}},
		Capabilities: []authority.Capability{authority.Shell},
		Commands:     authority.WorkspaceCommands,
		Network:      authority.NoNetwork,
		ExpiresAt:    now.Add(12 * time.Hour),
	}
	participant := authority.Participant{
		ParticipantID:     "participant",
		Role:              authority.Main,
		MutationOwnership: authority.NoOwnership,
		Grant: authority.Grant{
			Identity:           binding.Identity,
			AuthorityID:        "authority",
			ComputerID:         "computer",
			ComputerGeneration: 4,
			Policy:             policy,
		},
	}
	approval := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 4,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "code",
			Root:        "/workspace/code",
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
			ShellVerified: true,
		}},
		Capabilities: []authority.Capability{authority.Shell},
		Commands:     authority.WorkspaceCommands,
		Network:      authority.NoNetwork,
		ExpiresAt:    now.Add(12 * time.Hour),
	}
	e := &Execution{
		Bound: binding,
		Until: now.Add(15 * time.Second),
		P:     participant,
		A:     approval,
	}
	r := &Reservation{
		E:      e,
		Status: repoport.Reserved,
	}
	g := &sync.Mutex{}
	child := &CompletionChild{
		TerminalChild: &TerminalChild{
			Stdout: stdout,
			Stderr: stderr,
		},
		Name:         "owned-child",
		Gate:         g,
		CancelStatus: process.CancelStatusRequested,
	}
	launch := &Launch{
		Sealed: process.Seal{
			Digest:       strings.Repeat("a", 64),
			WorkspaceID:  "code",
			Root:         "/workspace/code",
			Cwd:          "/workspace/code",
			RootIdentity: approval.Workspaces[0].RootIdentity,
		},
		Child: child,
	}
	f := Owned{
		Child:  child,
		Launch: launch,
		Lease:  &Lease{Execution: e},
		Clock:  timing,
		R:      r,
		Gate:   g,
	}
	f.Open(t)
	if startChild {
		Start(t, f.S)
	}
	return f
}

// Open captures the command of the fixture's launch as it is now.
func (f *Owned) Open(t *testing.T) {
	t.Helper()
	s, err := Engine(f.Gate, f.Clock).Open(capabilityport.ProcessStart{
		OperationID:  "operation",
		Scope:        Scope(),
		Lease:        f.Lease,
		Prepared:     f.Launch,
		Reservations: f.R,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.S = s
}

func Start(t *testing.T, s capabilityport.Process) {
	t.Helper()
	out, err := s.Dispatch(context.Background())
	if err != nil || out != "owned-child" {
		t.Fatalf("start: %v %v", out, err)
	}
}

func Complete(t *testing.T, f Owned) {
	t.Helper()
	if err := f.S.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func WorkspaceOf(seal process.Seal, e *Execution) *Workspace {
	return &Workspace{
		Value: &clientport.ObservedWorkspace{
			WorkspaceID:  seal.WorkspaceID,
			Root:         seal.Root,
			RootIdentity: seal.RootIdentity,
		},
		E: e,
	}
}

func Scope() process.ConnectorScope {
	return process.ConnectorScope{
		ConnectionID: "configured",
		Host: connector.Host{
			Client:              identity.ChatGPT,
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			BuildID:             "build",
			RuntimeID:           "runtime",
			LaunchDigest:        strings.Repeat("b", 64),
			ConnectorGeneration: 2,
		},
		OwnerID:            "owner",
		ComputerID:         "computer",
		CallID:             "original-call",
		ComputerGeneration: 4,
		Generation:         7,
	}
}

// Pure coherent-owner and child fixtures only: no native filesystem, process,
// provider, journal, package or production route is exercised here.
func ReadAuthority(c *Clock, original *Execution) *Execution {
	p, a := original.P.Clone(), original.A.Clone()
	p.Grant.Capabilities = []authority.Capability{authority.Read}
	p.Grant.Commands = authority.NoCommands
	p.Grant.ExpiresAt = c.At.Add(authority.OrdinaryExecutionLifetime)
	a.Capabilities = []authority.Capability{authority.Read}
	a.Commands = authority.NoCommands
	a.Workspaces[0].ShellVerified = false
	return &Execution{
		Bound: original.Bound,
		Until: p.Grant.ExpiresAt,
		P:     p,
		A:     a,
	}
}

func Unknown(t *testing.T, err error) {
	t.Helper()
	var failure *domain.ProcessFailure
	if !errors.As(err, &failure) || !failure.Unknown {
		t.Fatalf("not classified unknown: %v", err)
	}
}

func FullGrant(e *Execution) {
	e.P.MutationOwnership = authority.TaskOwnership
	e.P.Grant.Commands, e.A.Commands = authority.FullCommands, authority.FullCommands
	e.P.Grant.Network, e.A.Network = authority.ApprovedNetwork, authority.ApprovedNetwork
	e.P.Grant.Capabilities, e.A.Capabilities = []authority.Capability{authority.Shell}, []authority.Capability{authority.Shell}
	e.P.Grant.Workspaces, e.A.Workspaces = nil, nil
}

type Stored struct {
	Journal
	Result *process.Completion
	Err    error
	Loads  []mutation.Identity
}

func (s *Stored) LoadProcessTerminal(_ context.Context, params repoport.LoadProcessTerminalParams) (*process.Completion, error) {
	id := params.Identity
	s.Loads = append(s.Loads, id)
	return s.Result, s.Err
}

// Measured stands for the adapter's codec where only an ordinary size matters.
type Measured struct{}

func (Measured) Size(details process.AuditDetails) (int, error) {
	encoded, err := json.Marshal(details)
	return len(encoded), err
}

// Ledger is one root's operation ledger for process attempts: one
// gate, a record per operation and the ledger state.
type Ledger[A Attempt] struct {
	Gate    sync.Mutex
	Held    atomic.Bool
	State   ledger.State
	Records map[string]*Record[A]
	Claims  []string
	Claim   error
}

type Record[A Attempt] struct {
	Attempt A
	Pending bool
	Settled bool
	Failure error
	Rested  bool
}

func NewLedger[A Attempt]() *Ledger[A] {
	return &Ledger[A]{Records: map[string]*Record[A]{}}
}

func (l *Ledger[A]) AdmitOperation(_ context.Context, a repoport.LedgerAdmission[A]) (ledger.Refusal, error) {
	refusal := ledger.Admitted
	l.WithGate(func(held repoport.LedgerHeld[A]) {
		if refusal = a.Decide(held); refusal == ledger.Admitted {
			l.Records[a.OperationID] = &Record[A]{
				Attempt: a.Attempt,
				Pending: true,
			}
		}
	})
	if refusal != ledger.Admitted {
		return refusal, nil
	}
	l.Claims = append(l.Claims, a.OperationID)
	return ledger.Admitted, l.Claim
}

func (l *Ledger[A]) WithGate(fn func(repoport.LedgerHeld[A])) {
	l.Gate.Lock()
	l.Held.Store(true)
	defer func() { l.Held.Store(false); l.Gate.Unlock() }()
	fn(Held[A]{l})
}

type Held[A Attempt] struct {
	L *Ledger[A]
}

func (h Held[A]) Attempt(id string) *repoport.AttemptResult[A] {
	r := h.L.Records[id]
	if r == nil {
		return nil
	}
	return &repoport.AttemptResult[A]{Value: r.Attempt}
}

func (h Held[A]) Entry(id string) ledger.Entry {
	r := h.L.Records[id]
	if r == nil {
		return ledger.Entry{Missing: true}
	}
	entry := ledger.Entry{
		Phase:   ledger.PhaseOf(r.Pending, r.Settled),
		Earlier: r.Rested,
		Rested:  r.Rested,
	}
	var none A
	if r.Attempt != none {
		p := r.Attempt.Process()
		entry.Process = &p
	}
	return entry
}

func (h Held[A]) Failure(id string) error {
	return h.L.Records[id].Failure
}

func (h Held[A]) Finish(p repoport.LedgerFinishParams) {
	r := h.L.Records[p.ID]
	r.Failure, r.Pending, r.Settled = p.Outcome.Failure, false, p.Outcome.Settled
}

func (h Held[A]) Fail(p repoport.FailParams) {
	h.L.Records[p.ID].Failure = p.Err
}

func (h Held[A]) Settle(p repoport.SettleParams) {
	h.L.Records[p.ID].Settled = p.Settled
}

func (h Held[A]) State() *ledger.State {
	return &h.L.State
}

func (h Held[A]) Len() int {
	return len(h.L.Records)
}

func (h Held[A]) Attempts() func(func(string, A) bool) {
	return func(yield func(string, A) bool) {
		var none A
		for id, r := range h.L.Records {
			if r.Attempt != none && !yield(id, r.Attempt) {
				return
			}
		}
	}
}

func (h Held[A]) Entries() ledger.Entries {
	return func(yield func(ledger.Entry) bool) {
		for id := range h.L.Records {
			if !yield(h.Entry(id)) {
				return
			}
		}
	}
}

// Slot is one live slot; equal values are the same incarnation.
type Slot struct {
	Connection string
	Level      authority.Commands
	Id         int
	Served     connector.Host
	Live       bool
	Lease      capabilityport.Execution
	Stale      *bool
	AdmitFn    func() error
}

func (s Slot) ConnectionID() string {
	if s.Connection != "" {
		return s.Connection
	}
	return "configured"
}
func (s Slot) Background(lease capabilityport.Execution) capabilityport.Execution { return lease }

func (s Slot) Host() connector.Host { return s.Served }

func (s Slot) Publication() identity.Publication {
	return identity.Publication{Generation: "4"}
}

func (s Slot) Execution() identity.Execution {
	return identity.Execution{
		Generation:    "7",
		ParticipantID: "participant",
	}
}

func (s Slot) Binding() identity.Binding {
	return identity.Binding{}
}

func (s Slot) Commands() authority.Commands { return s.Level }
func (s Slot) Sealed() authority.Approval {
	return authority.Approval{Commands: s.Level}
}

func (s Slot) Routed() bool { return s.Live }

func (s Slot) Ready() bool { return s.Live }

func (s Slot) Admit(context.Context, authority.Capability) (capabilityport.Execution, error) {
	if s.AdmitFn != nil {
		if err := s.AdmitFn(); err != nil {
			return nil, err
		}
	}
	return s.Lease, nil
}

func (s Slot) Current(_ context.Context, inspect func(bool) error) error {
	return inspect(s.Stale == nil || !*s.Stale)
}

// Timers never fires.
type Timers struct{}

func (Timers) Timer(time.Duration) (<-chan time.Time, func() bool) {
	return make(chan time.Time), func() bool { return true }
}

func (Timers) Ticker(time.Duration) (<-chan time.Time, func()) {
	return make(chan time.Time), func() {}
}

// Journal is a working journal that holds nothing: it reserves only with
// the reservation it was given, and publishes nothing.
type Journal struct {
	Reservation repoport.ProcessReservation
}

func (j *Journal) ConnectorProcessReservation(process.ConnectorScope) (repoport.ProcessReservation, error) {
	if j.Reservation == nil {
		return nil, errors.New("no reservation")
	}
	return j.Reservation, nil
}

func (j *Journal) PublishProcessTerminal(context.Context, process.Completion) (string, error) {
	return "", errors.New("no publication")
}

func (j *Journal) LoadProcessTerminal(context.Context, repoport.LoadProcessTerminalParams) (*process.Completion, error) {
	return nil, nil
}

func (j *Journal) LoadProcessOutput(context.Context, repoport.LoadProcessOutputParams) ([][]byte, error) {
	return nil, errors.New("no such output")
}

func FailureOf(t *testing.T, err error) *domain.ProcessFailure {
	t.Helper()
	var failure *domain.ProcessFailure
	if !errors.As(err, &failure) {
		t.Fatalf("not a process failure: %v", err)
	}
	return failure
}

type Publisher struct {
	Journal
	Digest    string
	Err       error
	Publishes int
	UnderGate bool
	L         *atomic.Bool
}

func (p *Publisher) PublishProcessTerminal(context.Context, process.Completion) (string, error) {
	p.Publishes++
	p.UnderGate = p.UnderGate || p.L.Load()
	return p.Digest, p.Err
}

type processInputs struct {
	lock   *sync.Mutex
	timing clock.Clock
}

func (p processInputs) NewGate() gate.Gate {
	if p.lock != nil {
		return p.lock
	}
	return &sync.Mutex{}
}
func (p processInputs) CurrentClock() clock.Clock { return p.timing }
