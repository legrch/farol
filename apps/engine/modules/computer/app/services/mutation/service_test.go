package mutation

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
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

type executionFixture struct {
	lease  *testLease
	store  *testStore
	native *testNative
	clock  *testClock
}

func newExecutionFixture(t *testing.T) executionFixture {
	t.Helper()
	now := time.Unix(1700000000, 0)
	watch := &testClock{now: now}
	binding := authority.Binding{
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 1,
		},
		ParticipantID: "participant",
		TurnID:        "turn",
	}
	policy := authority.Policy{
		ExpiresAt: now.Add(15 * time.Second),
		Workspaces: []authority.Scope{{
			WorkspaceID: "work",
			Root:        "/work",
			Mode:        authority.Subtree,
			Access:      authority.WriteAccess,
		}},
		Capabilities: []authority.Capability{authority.Write},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
	}
	lease := &testLease{
		binding:  binding,
		deadline: now.Add(15 * time.Second),
		p: authority.Participant{
			ParticipantID:     binding.ParticipantID,
			Role:              authority.Main,
			MutationOwnership: authority.TaskOwnership,
			Grant: authority.Grant{
				Identity:           binding.Identity,
				AuthorityID:        "grant",
				ComputerID:         "computer",
				ComputerGeneration: 7,
				Policy:             policy,
			},
		},
		a: authority.Approval{
			OwnerID:    "owner",
			ComputerID: "computer",
			Generation: 7,
			ExpiresAt:  now.Add(time.Hour),
			Workspaces: []authority.ApprovedWorkspace{{
				WorkspaceID: "work",
				Root:        "/work",
				Access:      authority.WriteAccess,
				RootIdentity: authority.RootIdentity{
					Device: "7",
					Inode:  "2",
				},
			}},
			Capabilities: []authority.Capability{authority.Write},
		},
	}
	store := &testStore{lease: lease}
	native := &testNative{lease: lease}
	return executionFixture{
		lease:  lease,
		store:  store,
		native: native,
		clock:  watch,
	}
}

// records are the journal of a fixture's writes, which runs no process.
type records struct {
	repoport.MutationRepository
	repoport.ProcessJournal
}

// engine is the engine of one edit over the fixture's owners, as composition
// hands it to the operations.
func (f executionFixture) engine(digester clientport.MutationDigester) *mutationcap.Capability {
	return mutationcap.New(mutationcap.Deps{
		Writes: capabilityport.MutationOwners{
			Repository: records{MutationRepository: f.store},
			Native:     f.native,
			Digester:   digester,
		},
		Gate:  lockStub(func() gate.Gate { return &sync.Mutex{} }),
		Clock: currentClockStub(func() clock.Clock { return f.clock }),
	})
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

// ownRecords is this root's own ledger with the fake view of its edits.
type ownRecords struct {
	repoport.ConnectorLedger
	view repoport.Ledger[*writecap.Attempt]
}

func (r ownRecords) Mutations() (repoport.Ledger[*writecap.Attempt], error) {
	return r.view, nil
}

// writes are the attempts over a fake ledger, as composition hands them to the
// operations.
func writes(l *mutationLedger) *writecap.Capability {
	return writecap.New(writecap.Deps{Writer: writerStub(func() writecap.Writer {
		return writecap.Writer{
			Records: ownRecords{view: l},
			Joined:  true,
		}
	})})
}

// attempted is an attempt of the target that never had an engine, as one just
// admitted.
func attempted(t *testing.T, workspace, path string) *writecap.Attempt {
	t.Helper()
	l := &mutationLedger{records: map[string]*mutationRecord{}}
	if _, err := writes(l).Begin(context.Background(), capabilityport.WriteAttempt{
		Client:      identity.ChatGPT,
		OperationID: "op",
		Workspace:   workspace,
		Path:        path,
	}); err != nil {
		t.Fatal(err)
	}
	return l.records["op"].attempt
}

// Every port is read before an attempt is admitted, and a missing one refuses.
func TestEveryPortIsNeededBeforeAnAttempt(t *testing.T) {
	for name, remove := range map[string]func(*Deps){
		"writes":    func(d *Deps) { d.Writes = nil },
		"no ledger": func(d *Deps) { d.Writes = writecap.New(writecap.Deps{}) },
		"identity":  func(d *Deps) { d.Identity = nil },
		"engine":    func(d *Deps) { d.Engine = nil },
		"no engine": func(d *Deps) { d.Engine = engineStub(func() capabilityport.MutationEngine { return nil }) },
		"clock":     func(d *Deps) { d.Clock = nil },
		"no clock":  func(d *Deps) { d.Clock = currentClockStub(func() clock.Clock { return nil }) },

		"no digester": func(d *Deps) { d.Digester = digestStub(func() clientport.MutationDigester { return nil }) },
	} {
		h := newMutationHarness(t)
		remove(&h.d)
		_, err := For(New(h.d), h.slot).MutateWorkspace(context.Background(), h.command("op"))
		boundaryCode(t, err, "COMPUTER_INVALID_REQUEST")
		if len(h.l.records) != 0 {
			t.Fatal(name, "admitted an attempt")
		}
	}
}

type identityStub func() clientport.ConnectorIdentity

func (f identityStub) Identity() clientport.ConnectorIdentity {
	return f()
}

type currentClockStub func() clock.Clock

func (f currentClockStub) CurrentClock() clock.Clock {
	return f()
}

type engineStub func() capabilityport.MutationEngine

func (f engineStub) Engine() capabilityport.MutationEngine {
	return f()
}

type digestStub func() clientport.MutationDigester

func (f digestStub) Digester() clientport.MutationDigester {
	return f()
}

func (engineStub) Digester() clientport.MutationDigester {
	panic("unexpected digester")
}
func (digestStub) Engine() capabilityport.MutationEngine {
	panic("unexpected engine")
}

type lockStub func() gate.Gate

func (f lockStub) NewGate() gate.Gate {
	return f()
}

type writerStub func() writecap.Writer

func (f writerStub) WriterName() writecap.Writer {
	return f()
}
