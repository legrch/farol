package process

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Every producer below is an in-memory boundary double. These tests do NOT
// spawn native children or qualify a sandbox, journal, provider or supervisor.
type testClock struct {
	now time.Time
}

func (c *testClock) Now() time.Time { return c.now }

type startedExecution struct {
	binding    authority.Binding
	deadline   time.Time
	p          authority.Participant
	a          authority.Approval
	inCallback bool
	revoked    bool
	count      int
	rawError   error
	after      func()
}

func (e *startedExecution) Binding() authority.Binding { return e.binding }

func (e *startedExecution) Deadline() time.Time { return e.deadline }

func (e *startedExecution) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	inspect := params.Inspect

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
			err = inspect(authority.Snapshot{})
			continue
		}
		p, a := e.p.Clone(), e.a.Clone()
		err = inspect(authority.Snapshot{
			Participant: &p,
			Approval:    &a,
		})
	}
	if e.after != nil {
		e.after()
	}
	return err
}

type reservation struct {
	e       *startedExecution
	status  repoport.ReservationStatus
	calls   int
	before  func()
	corrupt bool
	err     error
}

func (r *reservation) ReserveProcess(_ context.Context, intent process.Intent) (*repoport.ProcessReceipt, error) {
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
	return &repoport.ProcessReceipt{
		Status: r.status,
		Intent: intent,
	}, nil
}

type prepared struct {
	e        *startedExecution
	seal     process.Seal
	child    *child
	calls    int
	err      error
	before   func()
	deadline time.Time
}

// MatchesPolicy finds the policy of every snapshot unchanged.
func (*prepared) MatchesPolicy(authority.Snapshot) bool { return true }

func (p *prepared) Seal() process.Seal { return p.seal }

func (p *prepared) Spawn(ctx context.Context, r clientport.Spawn) (clientport.Child, error) {
	if p.e.inCallback {
		panic("spawn under authority gate")
	}
	p.calls++
	p.deadline = r.Deadline
	if p.before != nil {
		p.before()
	}
	if err := r.Check(ctx); err != nil {
		return nil, &domain.NativeFailure{}
	}
	if p.err != nil {
		return nil, p.err
	}
	return p.child, nil
}

type child struct {
	handle       string
	e            *startedExecution
	observation  process.Observation
	reads        int
	cancels      int
	afterRead    func()
	readError    error
	cancelError  error
	cancelStatus process.CancelStatus
}

func (c *child) Handle() string {
	if c.handle != "" {
		return c.handle
	}
	return "owned-child"
}

func (c *child) Read(_ context.Context, w process.Window) (*process.Observation, error) {
	if c.e.inCallback {
		panic("native read under authority gate")
	}
	c.reads++
	if c.afterRead != nil {
		c.afterRead()
	}
	if c.readError != nil {
		return nil, c.readError
	}
	out := c.observation
	out.Handle = c.Handle()
	out.StdoutOffset = w.StdoutOffset
	out.StderrOffset = w.StderrOffset
	return &out, nil
}

func (c *child) Cancel(context.Context) (*clientport.CancelReceipt, error) {
	c.cancels++
	if c.cancelError != nil {
		return nil, c.cancelError
	}
	return &clientport.CancelReceipt{
		Handle: c.Handle(),
		Status: c.cancelStatus,
	}, nil
}

const (
	MaximumOutput = process.MaximumOutput
	windowBytes   = process.WindowBytes
)

// opened is one command of an engine over the given gate and clock.
func opened(operation string, scope process.ConnectorScope, lease capabilityport.Execution, prepared clientport.Prepared, reservations repoport.ProcessReservation, lock gate.Gate, now clock.Clock) (*live, error) {
	made, err := New(Deps{
		Gate:  newGateStub(func() gate.Gate { return lock }),
		Clock: currentClockStub(func() clock.Clock { return now }),
	}).Open(capabilityport.ProcessStart{
		OperationID:  operation,
		Scope:        scope,
		Lease:        lease,
		Prepared:     prepared,
		Reservations: reservations,
	})
	if err != nil {
		return nil, err
	}
	return made.(*live), nil
}

// outputCommand names one window of one child.
type outputCommand struct {
	Tail         bool
	Handle       string
	StdoutOffset uint64
	StderrOffset uint64
}

func (r outputCommand) window() process.Window {
	return process.Window{
		StdoutOffset: r.StdoutOffset,
		StderrOffset: r.StderrOffset,
		Tail:         r.Tail,
	}
}

// output reads the live child under its own execution lease, which shows the
// facts of the read without a READ lifetime of its own.
func (s *live) output(ctx context.Context, request outputCommand) (*process.Reading, error) {
	return s.read(ctx, request.Handle, request.window(), s.withCurrent)
}

// observationAuthority is a READ lifetime without its connector's correlation.
type observationAuthority interface {
	repoport.AccessRepository
	Binding() authority.Binding
	Deadline() time.Time
}

func setup(t *testing.T) (*live, *testClock, *startedExecution, *reservation, *prepared) {
	t.Helper()
	now := time.UnixMilli(1900000000000)
	c := &testClock{now}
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
	e := &startedExecution{
		binding:  binding,
		deadline: now.Add(15 * time.Second),
		p:        participant,
		a:        approval,
	}
	r := &reservation{
		e:      e,
		status: repoport.Reserved,
	}
	p := &prepared{
		e: e,
		seal: process.Seal{
			Digest:       strings.Repeat("a", 64),
			WorkspaceID:  "code",
			Root:         "/workspace/code",
			Cwd:          "/workspace/code",
			RootIdentity: approval.Workspaces[0].RootIdentity,
		},
	}
	p.child = &child{
		e:            e,
		cancelStatus: process.CancelStatusRequested,
		observation: process.Observation{
			Root:              process.RootRunning,
			GroupCleanup:      process.CleanupPending,
			DescendantCleanup: process.CleanupPending,
		},
	}
	service, err := opened("operation", connectorScopeDouble(), e, p, r, &sync.Mutex{}, c)
	if err != nil {
		t.Fatal(err)
	}
	return service, c, e, r, p
}

func start(t *testing.T, s *live) {
	t.Helper()
	out, err := s.Dispatch(context.Background())
	if err != nil || out != "owned-child" {
		t.Fatalf("start: %v %v", out, err)
	}
}

func unknown(t *testing.T, err error) {
	t.Helper()
	var failure *domain.ProcessFailure
	if !errors.As(err, &failure) || !failure.Unknown {
		t.Fatalf("not classified unknown: %v", err)
	}
}

// Pure policy-correlation double. It does not produce native qualification.
type policyPrepared struct {
	*prepared
	matches bool
	checks  int
}

func (p *policyPrepared) MatchesPolicy(snapshot authority.Snapshot) bool {
	if !p.e.inCallback || snapshot.Participant == nil || snapshot.Approval == nil {
		panic("policy comparison outside coherent snapshot")
	}
	p.checks++
	return p.matches
}

func failureOf(t *testing.T, err error) *domain.ProcessFailure {
	t.Helper()
	var failure *domain.ProcessFailure
	if !errors.As(err, &failure) {
		t.Fatalf("not a process failure: %v", err)
	}
	return failure
}

func connectorScopeDouble() process.ConnectorScope {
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

// All authorities, physical observations, reservations and children in this
// file are labelled in-memory doubles. No native IO/qualification, spawned
// process, signals, provider or durable repository is exercised.
type connectorReadDouble struct {
	observationAuthority
	selected process.ReadScope
}

func (d *connectorReadDouble) ConnectorScope() process.ReadScope { return d.selected }

func connectorReadSelectionDouble(c *testClock, original *startedExecution) (*connectorReadDouble, *startedExecution) {
	read := readAuthority(c, original)
	read.binding.SessionID = "reconnected-session"
	read.binding.TaskID = "reconnected-work"
	read.binding.TaskEpoch++
	read.binding.ParticipantID = "reconnected-participant"
	read.binding.TurnID = "reconnected-turn"
	read.p.ParticipantID = read.binding.ParticipantID
	read.p.Grant.Identity = read.binding.Identity
	read.p.Grant.AuthorityID = "reconnected-admission"
	read.p.Grant.ComputerGeneration = 9
	read.a.Generation = 9
	host := connectorScopeDouble().Host
	host.BackendGeneration = "later-backend"
	host.BuildID = "later-build"
	host.RuntimeID = "later-runtime"
	host.LaunchDigest = strings.Repeat("c", 64)
	host.ConnectorGeneration = 12
	return &connectorReadDouble{
		observationAuthority: read,
		selected: process.ReadScope{
			ConnectionID:       "configured",
			Host:               host,
			OwnerID:            "owner",
			ComputerID:         "computer",
			ComputerGeneration: 9,
		},
	}, read
}

// Pure coherent-owner and child fixtures only: no native filesystem, process,
// provider, journal, package or production route is exercised here.
func readAuthority(c *testClock, original *startedExecution) *startedExecution {
	p, a := original.p.Clone(), original.a.Clone()
	p.Grant.Capabilities = []authority.Capability{authority.Read}
	p.Grant.Commands = authority.NoCommands
	p.Grant.ExpiresAt = c.now.Add(authority.OrdinaryExecutionLifetime)
	a.Capabilities = []authority.Capability{authority.Read}
	a.Commands = authority.NoCommands
	a.Workspaces[0].ShellVerified = false
	return &startedExecution{
		binding:  original.binding,
		deadline: p.Grant.ExpiresAt,
		p:        p,
		a:        a,
	}
}

// connected gives s the provenance of a connector launch, and current the
// correlation of that connector's later READ.
func connected(s *live, current observationAuthority) *connectorReadDouble {
	scope := connectorScopeDouble()
	s.connector = scope
	return &connectorReadDouble{
		observationAuthority: current,
		selected: process.ReadScope{
			ConnectionID:       scope.ConnectionID,
			Host:               scope.Host,
			OwnerID:            scope.OwnerID,
			ComputerID:         scope.ComputerID,
			ComputerGeneration: scope.ComputerGeneration,
		},
	}
}

type observedWorkspace struct {
	value  *clientport.ObservedWorkspace
	e      *startedExecution
	calls  int
	err    error
	before func()
}

func (w *observedWorkspace) ObserveWorkspace(context.Context) (*clientport.ObservedWorkspace, error) {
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

func workspaceFixture(s *live, e *startedExecution) *observedWorkspace {
	seal := s.intent.Seal
	return &observedWorkspace{
		value: &clientport.ObservedWorkspace{
			WorkspaceID:  seal.WorkspaceID,
			Root:         seal.Root,
			RootIdentity: seal.RootIdentity,
		},
		e: e,
	}
}

func TestBoundaryPreservesClosedNativeRefusalReasons(t *testing.T) {
	for _, reason := range []domain.NativeRefusalReason{
		domain.RefusalAdmissionPolicy, domain.RefusalConfinementPolicy, domain.RefusalExecutableIntegrity,
		domain.RefusalWorkspaceRootIdentity, domain.RefusalCwdFence, domain.RefusalDirectoryPolicy,
		domain.RefusalFilesystemPolicy, domain.RefusalRuntimeIntegrity, domain.RefusalHelperPreflight, domain.RefusalUnclassified,
	} {
		t.Run(string(reason), func(t *testing.T) {
			var got *domain.ProcessFailure
			if !errors.As(boundary(&domain.NativeFailure{Reason: reason}), &got) || got.Code != "PROCESS_NATIVE_REFUSED" || got.Unknown || got.NativeRefusalReason != reason {
				t.Fatalf("reason lost: %#v", got)
			}
		})
	}
}

func TestBoundaryDoesNotDiscloseUnknownReasonOrReclassifyUnknownEffect(t *testing.T) {
	for _, reason := range []domain.NativeRefusalReason{"", "future_reason", "/outside/private token=fixture"} {
		var got *domain.ProcessFailure
		errors.As(boundary(&domain.NativeFailure{Reason: reason}), &got)
		if got.NativeRefusalReason != domain.RefusalUnclassified {
			t.Fatalf("untrusted reason escaped: %#v", got)
		}
		errors.As(boundary(&domain.NativeFailure{
			Reason:  reason,
			Unknown: true,
		}), &got)
		if got.Code != "PROCESS_OUTCOME_UNKNOWN" || !got.Unknown || got.NativeRefusalReason != "" {
			t.Fatalf("unknown effect changed: %#v", got)
		}
	}
}

type currentClockStub func() clock.Clock

func (f currentClockStub) CurrentClock() clock.Clock {
	return f()
}

type newGateStub func() gate.Gate

func (f newGateStub) NewGate() gate.Gate {
	return f()
}
