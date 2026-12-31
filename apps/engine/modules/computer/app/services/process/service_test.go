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
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Every producer below is an in-memory boundary double. These tests do NOT
// spawn native children or qualify a sandbox, journal, provider or supervisor.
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
