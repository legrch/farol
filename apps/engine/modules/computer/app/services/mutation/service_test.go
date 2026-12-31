package mutation

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/port/gate"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Entirely injected policy, clock, journal and native observations. These tests
// do not qualify real Task/Chat, disk durability, native syscalls or live routing.
// Entirely injected policy, clock, journal and native observations. These tests
// do not qualify real Task/Chat, disk durability, native syscalls or live routing.
type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time { return c.now }

type testLease struct {
	binding  authority.Binding
	deadline time.Time
	p        authority.Participant
	a        authority.Approval
	calls    int
	hook     func(int)
	inside   bool
}

func (l *testLease) Binding() authority.Binding { return l.binding }

func (l *testLease) Deadline() time.Time { return l.deadline }

func (l *testLease) WithSnapshot(_ context.Context, id string, inspect func(port.AccessSnapshot) error) error {
	l.calls++
	if l.hook != nil {
		l.hook(l.calls)
	}
	if id != l.binding.ParticipantID {
		return errors.New("wrong participant")
	}
	l.inside = true
	defer func() { l.inside = false }()
	p, a := l.p.Clone(), l.a.Clone()
	return inspect(port.AccessSnapshot{Participant: &p, Approval: &a})
}

type testDigest struct{}

func (testDigest) RequestSize(client.MutationDigestInput) (int, error) { return 0, nil }

func (testDigest) Digest(in client.MutationDigestInput) (string, error) {
	v := in.Operation.(state.Write)
	if v.Content == "different" {
		return strings.Repeat("b", 64), nil
	}
	return strings.Repeat("a", 64), nil
}

type testStore struct {
	record                   *state.State
	admissions, saves, loads int
	admitHook                func()
	admitErr, saveErr        error
	lease                    *testLease
}

func (j *testStore) Admit(_ context.Context, record *state.State) (repo.MutationAdmission, error) {
	if j.lease.inside {
		panic("journal inside owner gate")
	}
	j.admissions++
	if j.admitHook != nil {
		j.admitHook()
	}
	if j.admitErr != nil {
		return repo.MutationAdmission{}, j.admitErr
	}
	if j.record != nil {
		copy := j.record.Clone()
		return repo.MutationAdmission{Status: repo.MutationExisting, Record: &copy}, nil
	}
	copy := record.Clone()
	j.record = &copy
	out := copy.Clone()
	return repo.MutationAdmission{Status: repo.MutationAdmitted, Record: &out}, nil
}

func (j *testStore) Load(_ context.Context, _ state.Identity) (*state.State, error) {
	if j.lease.inside {
		panic("load inside gate")
	}
	j.loads++
	if j.record == nil {
		return nil, nil
	}
	copy := j.record.Clone()
	return &copy, nil
}

func (j *testStore) Save(_ context.Context, r *state.State) error {
	if j.lease.inside {
		panic("save inside gate")
	}
	j.saves++
	if j.saveErr != nil {
		return j.saveErr
	}
	copy := r.Clone()
	j.record = &copy
	return nil
}

type testNative struct {
	lease *testLease
	calls int
	run   func(context.Context, storeport.MutationRequest) (*storeport.MutationReceipt, error)
}

func (n *testNative) Mutate(ctx context.Context, r storeport.MutationRequest) (*storeport.MutationReceipt, error) {
	if n.lease.inside {
		panic("native inside owner gate")
	}
	n.calls++
	if n.run != nil {
		return n.run(ctx, r)
	}
	if err := r.BeforePublish(ctx); err != nil {
		return nil, err
	}
	return &storeport.MutationReceipt{Operation: "write", RelativePath: r.Operation.Path(), Bytes: 3, AfterSHA256: writtenHash}, nil
}

type executionFixture struct {
	lease  *testLease
	store  *testStore
	native *testNative
	clock  *testClock
}

func newExecutionFixture(t *testing.T) executionFixture {
	t.Helper()
	now := time.Unix(1700000000, 0)
	clock := &testClock{now: now}
	binding := authority.Binding{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1}, ParticipantID: "participant", TurnID: "turn"}
	policy := authority.Policy{ExpiresAt: now.Add(15 * time.Second), Workspaces: []authority.Scope{{WorkspaceID: "work", Root: "/work", Mode: authority.Subtree, Access: authority.WriteAccess}}, Capabilities: []authority.Capability{authority.Write}, Network: authority.NoNetwork, Commands: authority.NoCommands}
	lease := &testLease{binding: binding, deadline: now.Add(15 * time.Second), p: authority.Participant{ParticipantID: binding.ParticipantID, Role: authority.Main, MutationOwnership: authority.TaskOwnership, Grant: authority.Grant{Identity: binding.Identity, AuthorityID: "grant", ComputerID: "computer", ComputerGeneration: 7, Policy: policy}}, a: authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 7, ExpiresAt: now.Add(time.Hour), Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/work", Access: authority.WriteAccess, RootIdentity: authority.RootIdentity{Device: "7", Inode: "2"}}}, Capabilities: []authority.Capability{authority.Write}}}
	store := &testStore{lease: lease}
	native := &testNative{lease: lease}
	return executionFixture{lease: lease, store: store, native: native, clock: clock}
}

// records are the journal of a fixture's writes, which runs no process.
type records struct {
	repo.MutationRepository
	repo.ProcessJournal
}

// engine is the engine of one edit over the fixture's owners, as composition
// hands it to the operations.
func (f executionFixture) engine(digester client.MutationDigester) *mutationcap.Capability {
	return mutationcap.New(mutationcap.Dependencies{Writes: capability.MutationOwners{Repository: records{MutationRepository: f.store}, Native: f.native, Digester: digester},
		Gate: func() gate.Gate { return &sync.Mutex{} }, Clock: func() port.Clock { return f.clock }})
}

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var f *authority.Failure
	if !errors.As(err, &f) || f.Code != code {
		t.Fatalf("got %v; want %s", err, code)
	}
}

// writtenHash is that of the text "new", which these tests write.
const writtenHash = "11507a0e2f5e69d5dfa40a62a1bd7b6ee57e6bcd85c67c9b8431b36fff21c437"

// ownRecords is this root's own ledger with the fake view of its edits.
type ownRecords struct {
	repo.ConnectorLedger
	view repo.Ledger[*writecap.Attempt]
}

func (r ownRecords) Mutations() (repo.Ledger[*writecap.Attempt], error) { return r.view, nil }

// writes are the attempts over a fake ledger, as composition hands them to the
// operations.
func writes(l *mutationLedger) *writecap.Capability {
	return writecap.New(writecap.Dependencies{Writer: func() writecap.Writer {
		return writecap.Writer{Records: ownRecords{view: l}, Joined: true}
	}})
}

// attempted is an attempt of the target that never had an engine, as one just
// admitted.
func attempted(t *testing.T, workspace, path string) *writecap.Attempt {
	t.Helper()
	l := &mutationLedger{records: map[string]*mutationRecord{}}
	if _, err := writes(l).Begin(context.Background(), capability.WriteAttempt{OperationID: "op", Workspace: workspace, Path: path}); err != nil {
		t.Fatal(err)
	}
	return l.records["op"].attempt
}

// Every port is read before an attempt is admitted, and a missing one refuses.
func TestEveryPortIsNeededBeforeAnAttempt(t *testing.T) {
	for name, remove := range map[string]func(*Dependencies){
		"writes":      func(d *Dependencies) { d.Writes = nil },
		"no ledger":   func(d *Dependencies) { d.Writes = writecap.New(writecap.Dependencies{}) },
		"identity":    func(d *Dependencies) { d.Identity = nil },
		"engine":      func(d *Dependencies) { d.Engine = nil },
		"no engine":   func(d *Dependencies) { d.Engine = func() capability.MutationEngine { return nil } },
		"clock":       func(d *Dependencies) { d.Clock = nil },
		"no clock":    func(d *Dependencies) { d.Clock = func() port.Clock { return nil } },
		"valid":       func(d *Dependencies) { d.Valid = nil },
		"no digester": func(d *Dependencies) { d.Digester = func() client.MutationDigester { return nil } },
	} {
		h := newMutationHarness(t)
		remove(&h.d)
		_, err := For(New(h.d), h.slot).Mutate(context.Background(), h.command("op"))
		boundaryCode(t, err, "COMPUTER_INVALID_REQUEST")
		if len(h.l.records) != 0 {
			t.Fatal(name, "admitted an attempt")
		}
	}
}
