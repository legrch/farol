package mutation

import (
	"context"
	"errors"
	"reflect"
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
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Entirely injected policy, clock, journal and native observations. These tests
// do not qualify real Task/Chat, disk durability, native syscalls or live routing.
// Entirely injected policy, clock, journal and native observations. These tests
// do not qualify real Task/Chat, disk durability, native syscalls or live routing.
type testClock struct {
	now time.Time
}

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

func (l *testLease) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	inspect := params.Inspect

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
	return inspect(authority.Snapshot{
		Participant: &p,
		Approval:    &a,
	})
}

type testDigest struct{}

func (testDigest) RequestSize(clientport.MutationDigestInput) (int, error) {
	return 0, nil
}

func (testDigest) Digest(in clientport.MutationDigestInput) (string, error) {
	v := in.Operation.(mutation.Write)
	if v.Content == "different" {
		return strings.Repeat("b", 64), nil
	}
	return strings.Repeat("a", 64), nil
}

type testStore struct {
	record     *mutation.State
	admissions int
	saves      int
	loads      int
	admitHook  func()
	admitErr   error
	saveErr    error
	lease      *testLease
}

func (j *testStore) AdmitMutation(_ context.Context, record *mutation.State) (repoport.MutationAdmission, error) {
	if j.lease.inside {
		panic("journal inside owner gate")
	}
	j.admissions++
	if j.admitHook != nil {
		j.admitHook()
	}
	if j.admitErr != nil {
		return repoport.MutationAdmission{}, j.admitErr
	}
	if j.record != nil {
		copy := j.record.Clone()
		return repoport.MutationAdmission{
			Status: repoport.MutationExisting,
			Record: &copy,
		}, nil
	}
	copy := record.Clone()
	j.record = &copy
	out := copy.Clone()
	return repoport.MutationAdmission{
		Status: repoport.MutationAdmitted,
		Record: &out,
	}, nil
}

func (j *testStore) LoadMutation(_ context.Context, _ mutation.Identity) (*mutation.State, error) {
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

func (j *testStore) SaveMutation(_ context.Context, r *mutation.State) error {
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
	run   func(context.Context, clientport.MutateParams) (*mutation.Receipt, error)
}

func (n *testNative) Mutate(ctx context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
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
	return &mutation.Receipt{
		Operation:    "write",
		RelativePath: r.Operation.Path(),
		Bytes:        3,
		AfterSHA256:  writtenHash,
	}, nil
}

// records are the journal of a fixture's writes, which runs no process.
type records struct {
	repoport.MutationRepository
	repoport.ProcessJournal
}

// over is the capability over one fixture's owners.
func over(journal repoport.MutationRepository, native clientport.MutableWorkspace, digester clientport.MutationDigester, lock gate.Gate, now clock.Clock) *Capability {
	return New(Deps{
		Writes: capabilityport.MutationOwners{
			Repository: records{MutationRepository: journal},
			Native:     native,
			Digester:   digester,
		},
		Gate:  newGateStub(func() gate.Gate { return lock }),
		Clock: currentClockStub(func() clock.Clock { return now }),
	})
}

func newForConnectorExecution(selected mutation.Selection, lease capabilityport.Execution, journal repoport.MutationRepository, native clientport.MutableWorkspace, digester clientport.MutationDigester, lock gate.Gate, now clock.Clock) (*connectorService, error) {
	out, err := over(journal, native, digester, lock, now).Attempt(capabilityport.AttemptParams{
		Selected: selected,
		Lease:    lease,
	})
	service, _ := out.(*connectorService)
	return service, err
}

// command is one requested edit of a workspace.
type command struct {
	WorkspaceID string
	Operation   mutation.Operation
}

// execute runs a command on the connector's engine.
func execute(ctx context.Context, s *connectorService, c command) (*mutation.ConnectorOutcome, error) {
	edit, err := folder.NewEdit(c.WorkspaceID, c.Operation)
	if err != nil {
		return nil, err
	}
	return s.Execute(ctx, edit)
}

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var f *domain.AuthorityFailure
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
	name, now := "first", clock.Clock(nil)
	refused := errors.New("refused")
	gates := 0
	c := New(Deps{
		Writes: capabilityport.MutationOwners{
			Repository: records{MutationRepository: f.store},
			Native:     f.native,
			Digester:   ownerDigest{},
		},
		Gate: newGateStub(func() gate.Gate { gates++; return &sync.Mutex{} }),
		Identity: publicationIdentityStub(func() authority.PublicationIdentity {
			return authority.PublicationIdentity{
				ProfileID:  "profile",
				OwnerID:    name,
				ComputerID: "computer",
			}
		}),
		Authority: approvalStub(func(context.Context, identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
			return f.source, refused
		}),
		Clock:    currentClockStub(func() clock.Clock { return now }),
		Fallback: f.clock,
	})
	name = "owner"
	reader, err := c.Reader(capabilityport.ReaderParams{
		Operation:  "operation",
		Generation: 7,
	})
	if err != nil || reader.(*ownerObserver).selected != f.selected {
		t.Fatal(reader, err)
	}
	if out, err := c.Open(context.Background(), capabilityport.SettingsOpenParams{
		Operation:   "operation",
		Generation:  7,
		Publication: identity.Publication{},
	}); out != nil || err != refused {
		t.Fatal(out, err)
	}
	refused = nil
	c.d.Authority = approvalStub(func(context.Context, identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
		return f.source, refused
	})
	out, err := c.Open(context.Background(), capabilityport.SettingsOpenParams{
		Operation:   "operation",
		Generation:  7,
		Publication: identity.Publication{},
	})
	if err != nil || out.(*ownerService).engine.clock != clock.Clock(f.clock) || gates != 1 {
		t.Fatal("a root without a clock", out, err, gates)
	}
	now = &testClock{f.clock.now.Add(time.Second)}
	out, err = c.Open(context.Background(), capabilityport.SettingsOpenParams{
		Operation:   "operation",
		Generation:  7,
		Publication: identity.Publication{},
	})
	if err != nil || out.(*ownerService).engine.clock != now || out.(*ownerService).selected != f.selected || gates != 2 {
		t.Fatal("the root's clock", out, err, gates)
	}
}

type composingRoot struct {
	name string
}

// completeRoot is one complete root: its identity and the write owners.
func completeRoot() Deps {
	return Deps{
		ID: RootOf(&composingRoot{"root"}),
		Identity: publicationIdentityStub(func() authority.PublicationIdentity {
			return authority.PublicationIdentity{
				ProfileID:  "profile",
				OwnerID:    "owner",
				ComputerID: "computer",
			}
		}),
		Renew: refreshStub(func(context.Context) error { return nil }),
		Authority: approvalStub(func(context.Context, identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
			return nil, errors.New("authority")
		}),
		Clock:    currentClockStub(func() clock.Clock { return nil }),
		Fallback: &testClock{time.Unix(1, 0)},
		Gate:     newGateStub(func() gate.Gate { return nil }),
		Writes: capabilityport.MutationOwners{
			Repository: struct {
				repoport.MutationJournal
			}{},
			Native: struct {
				clientport.MutableWorkspace
			}{},
			Digester: struct {
				clientport.MutationDigester
			}{},
		},
	}
}

func named(id string) bool {
	return id != ""
}

func TestRootNeedsAnIdentityEveryFunctionAndEveryWriteOwner(t *testing.T) {
	bound := func(profile, owner, computer string) func(*Deps) {
		return func(r *Deps) {
			r.Identity = publicationIdentityStub(func() authority.PublicationIdentity {
				return authority.PublicationIdentity{
					ProfileID:  profile,
					OwnerID:    owner,
					ComputerID: computer,
				}
			})
		}
	}
	for name, edit := range map[string]func(*Deps){
		"root":       func(r *Deps) { r.ID = RootID{} },
		"typed nil":  func(r *Deps) { r.ID = RootOf((*composingRoot)(nil)) },
		"identity":   func(r *Deps) { r.Identity = nil },
		"renew":      func(r *Deps) { r.Renew = nil },
		"authority":  func(r *Deps) { r.Authority = nil },
		"clock":      func(r *Deps) { r.Clock = nil },
		"fallback":   func(r *Deps) { r.Fallback = nil },
		"gate":       func(r *Deps) { r.Gate = nil },
		"profile":    bound("", "owner", "computer"),
		"owner":      bound("profile", "", "computer"),
		"computer":   bound("profile", "owner", ""),
		"repository": func(r *Deps) { r.Writes.Repository = nil },
		"native":     func(r *Deps) { r.Writes.Native = nil },
		"digester":   func(r *Deps) { r.Writes.Digester = nil },
	} {
		r := completeRoot()
		edit(&r)
		if err := r.Complete(); err == nil {
			t.Error(name)
		}
	}
	r := completeRoot()
	if err := r.Complete(); err != nil || !r.Ready() {
		t.Fatal("a complete root was refused", err)
	}
	for name, edit := range map[string]func(*Deps){
		"repository": func(r *Deps) { r.Writes.Repository = nil },
		"native":     func(r *Deps) { r.Writes.Native = nil },
		"digester":   func(r *Deps) { r.Writes.Digester = nil },
	} {
		r := completeRoot()
		edit(&r)
		if r.Ready() {
			t.Fatal("ready without", name)
		}
	}
}

// Only the composing root itself is served: another root of the same values is
// another one, and no root is none.
func TestRootServesOnlyItself(t *testing.T) {
	r, own := completeRoot(), &composingRoot{"root"}
	r.ID = RootOf(own)
	if !r.Serves(RootOf(own)) || r.Serves(RootOf(&composingRoot{"root"})) || r.Serves(RootID{}) || r.Serves(RootOf((*composingRoot)(nil))) {
		t.Fatal("another root was served")
	}
	if (&Deps{}).Serves(RootID{}) {
		t.Fatal("no root was served")
	}
}

func TestRootIsReadWhenCalled(t *testing.T) {
	r := completeRoot()
	name, now := "owner", clock.Clock(nil)
	r.Identity = publicationIdentityStub(func() authority.PublicationIdentity {
		return authority.PublicationIdentity{
			ProfileID:  "profile",
			OwnerID:    name,
			ComputerID: "computer",
		}
	})
	r.Clock = currentClockStub(func() clock.Clock { return now })
	if id, held := r.Held(); id.OwnerID != "owner" || held != r.Fallback {
		t.Fatal("a root without a clock", id, held)
	}
	name, now = "later", &testClock{time.Unix(2, 0)}
	if id, held := r.Held(); id != r.Identity.PublicationIdentity() || held != now {
		t.Fatal("held", id, held)
	}
}

// An owner that lost its root has no identity or clock.
func TestRootlessOwnerHoldsNothing(t *testing.T) {
	r := Deps{Writes: completeRoot().Writes}
	if id, now := r.Held(); !reflect.DeepEqual(id, authority.PublicationIdentity{}) || now != nil {
		t.Fatal(id, now)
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

type publicationIdentityStub func() authority.PublicationIdentity

func (f publicationIdentityStub) PublicationIdentity() authority.PublicationIdentity {
	return f()
}

type refreshStub func(ctx context.Context) error

func (f refreshStub) Refresh(ctx context.Context) error {
	return f(ctx)
}

type approvalStub func(ctx context.Context, v identity.Publication) (capabilityport.CurrentOwnerApproval, error)

func (f approvalStub) Approval(ctx context.Context, v identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
	return f(ctx, v)
}
