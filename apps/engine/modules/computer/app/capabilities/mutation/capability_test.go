package mutation

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	storeport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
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

// records are the journal of a fixture's writes, which runs no process.
type records struct {
	repo.MutationRepository
	repo.ProcessJournal
}

// over is the capability over one fixture's owners.
func over(journal repo.MutationRepository, native store.MutableWorkspace, digester client.MutationDigester, gate Gate, clock port.Clock) *Capability {
	return New(Dependencies{Writes: capability.MutationOwners{Repository: records{MutationRepository: journal}, Native: native, Digester: digester},
		Gate: func() Gate { return gate }, Clock: func() port.Clock { return clock }})
}

func newForConnectorExecution(selected state.Selection, lease capability.Execution, journal repo.MutationRepository, native store.MutableWorkspace, digester client.MutationDigester, gate Gate, clock port.Clock) (*connectorService, error) {
	out, err := over(journal, native, digester, gate, clock).Attempt(selected, lease)
	service, _ := out.(*connectorService)
	return service, err
}

// command is one requested edit of a workspace.
type command struct {
	WorkspaceID string
	Operation   state.Operation
}

// execute runs a command on the connector's engine.
func execute(ctx context.Context, s *connectorService, c command) (*state.ConnectorOutcome, error) {
	edit, err := folder.NewEdit(c.WorkspaceID, c.Operation)
	if err != nil {
		return nil, err
	}
	return s.Execute(ctx, edit)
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

// Every function of the dependencies is read at the call, so an engine is made
// under the identity, authority and clock that the root holds then.
func TestEveryFunctionIsReadAtTheCall(t *testing.T) {
	f := newOwnerFixture(t)
	name, clock := "first", port.Clock(nil)
	refused := errors.New("refused")
	gates := 0
	c := New(Dependencies{Writes: capability.MutationOwners{Repository: records{MutationRepository: f.store}, Native: f.native, Digester: ownerDigest{}},
		Gate: func() Gate { gates++; return &sync.Mutex{} },
		Identity: func() authority.PublicationIdentity {
			return authority.PublicationIdentity{ProfileID: "profile", OwnerID: name, ComputerID: "computer"}
		},
		Authority: func(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error) {
			return f.source, refused
		},
		Clock: func() port.Clock { return clock }, Fallback: f.clock})
	name = "owner"
	reader, err := c.Reader("operation", 7)
	if err != nil || reader.(*ownerObserver).selected != f.selected {
		t.Fatal(reader, err)
	}
	if out, err := c.Open(context.Background(), "operation", 7, wire.Publication{}); out != nil || err != refused {
		t.Fatal(out, err)
	}
	refused = nil
	c.d.Authority = func(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error) {
		return f.source, refused
	}
	out, err := c.Open(context.Background(), "operation", 7, wire.Publication{})
	if err != nil || out.(*ownerService).engine.clock != port.Clock(f.clock) || gates != 1 {
		t.Fatal("a root without a clock", out, err, gates)
	}
	clock = &testClock{f.clock.now.Add(time.Second)}
	out, err = c.Open(context.Background(), "operation", 7, wire.Publication{})
	if err != nil || out.(*ownerService).engine.clock != clock || out.(*ownerService).selected != f.selected || gates != 2 {
		t.Fatal("the root's clock", out, err, gates)
	}
}
