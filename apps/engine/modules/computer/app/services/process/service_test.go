package process

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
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

type prepared struct {
	e        *execution
	seal     processdomain.Seal
	child    *child
	calls    int
	err      error
	before   func()
	deadline time.Time
}

// MatchesPolicy finds the policy of every snapshot unchanged.
func (*prepared) MatchesPolicy(port.AccessSnapshot) bool { return true }

func (p *prepared) Seal() processdomain.Seal { return p.seal }

func (p *prepared) Spawn(ctx context.Context, r client.Spawn) (client.Child, error) {
	if p.e.inCallback {
		panic("spawn under authority gate")
	}
	p.calls++
	p.deadline = r.Deadline
	if p.before != nil {
		p.before()
	}
	if err := r.Check(ctx); err != nil {
		return nil, &processdomain.NativeFailure{}
	}
	if p.err != nil {
		return nil, p.err
	}
	return p.child, nil
}

type child struct {
	handle                 string
	e                      *execution
	observation            processdomain.Observation
	reads, cancels         int
	afterRead              func()
	readError, cancelError error
	cancelStatus           processdomain.CancelStatus
}

func (c *child) Handle() string {
	if c.handle != "" {
		return c.handle
	}
	return "owned-child"
}

func (c *child) Read(_ context.Context, w client.Window) (*processdomain.Observation, error) {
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

func (c *child) Cancel(context.Context) (*client.CancelReceipt, error) {
	c.cancels++
	if c.cancelError != nil {
		return nil, c.cancelError
	}
	return &client.CancelReceipt{Handle: c.Handle(), Status: c.cancelStatus}, nil
}

func setup(t *testing.T) (*Service, *clock, *execution, *reservation, *prepared) {
	t.Helper()
	now := time.UnixMilli(1900000000000)
	c := &clock{now}
	binding := authority.Binding{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 7}, ParticipantID: "participant", TurnID: "turn"}
	policy := authority.Policy{Workspaces: []authority.Scope{{WorkspaceID: "code", Root: "/workspace/code", Mode: authority.Subtree, Access: authority.ReadAccess}}, Capabilities: []authority.Capability{authority.Shell}, Commands: authority.WorkspaceCommands, Network: authority.NoNetwork, ExpiresAt: now.Add(12 * time.Hour)}
	participant := authority.Participant{ParticipantID: "participant", Role: authority.Main, MutationOwnership: authority.NoOwnership, Grant: authority.Grant{Identity: binding.Identity, AuthorityID: "authority", ComputerID: "computer", ComputerGeneration: 4, Policy: policy}}
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 4, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "code", Root: "/workspace/code", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}, ShellVerified: true}}, Capabilities: []authority.Capability{authority.Shell}, Commands: authority.WorkspaceCommands, Network: authority.NoNetwork, ExpiresAt: now.Add(12 * time.Hour)}
	e := &execution{binding: binding, deadline: now.Add(15 * time.Second), p: participant, a: approval}
	r := &reservation{e: e, status: repo.Reserved}
	p := &prepared{e: e, seal: processdomain.Seal{Digest: strings.Repeat("a", 64), WorkspaceID: "code", Root: "/workspace/code", Cwd: "/workspace/code", RootIdentity: approval.Workspaces[0].RootIdentity}}
	p.child = &child{e: e, cancelStatus: processdomain.CancelStatusRequested, observation: processdomain.Observation{Root: processdomain.RootRunning, GroupCleanup: processdomain.CleanupPending, DescendantCleanup: processdomain.CleanupPending}}
	service, err := New("operation", e, p, r, &sync.Mutex{}, c)
	if err != nil {
		t.Fatal(err)
	}
	return service, c, e, r, p
}

func start(t *testing.T, s *Service) {
	t.Helper()
	out, err := s.Dispatch(context.Background(), DispatchCommand{"operation"})
	if err != nil || out == nil || out.Handle != "owned-child" {
		t.Fatalf("start: %v %v", out, err)
	}
}

func unknown(t *testing.T, err error) {
	t.Helper()
	var failure *processdomain.Failure
	if !errors.As(err, &failure) || !failure.Unknown {
		t.Fatalf("not classified unknown: %v", err)
	}
}

// Path-bound approval: a reboot renumbers the volume, so the approval's saved
// pair goes stale while the seal carries the live preparation witness. Start
// joins the approval by workspace ID and path and still dispatches once.
func TestStartAcceptsRenumberedSavedPairAndDispatchesOnce(t *testing.T) {
	s, _, e, _, p := setup(t)
	e.a.Workspaces[0].RootIdentity.Device = "16777233"
	start(t, s)
	if p.calls != 1 {
		t.Fatal("renumbered saved pair did not dispatch exactly once")
	}
}

// Pure policy-correlation double. It does not produce native qualification.
type policyPrepared struct {
	*prepared
	matches bool
	checks  int
}

func (p *policyPrepared) MatchesPolicy(snapshot port.AccessSnapshot) bool {
	if !p.e.inCallback || snapshot.Participant == nil || snapshot.Approval == nil {
		panic("policy comparison outside coherent snapshot")
	}
	p.checks++
	return p.matches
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
