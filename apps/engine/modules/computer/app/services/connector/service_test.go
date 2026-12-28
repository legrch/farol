package connector_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/tests/support/files"
)

// Offline policy fixtures only. No native filesystem, host, process, transport,
// authentication, app, provider or actual connector lifecycle is exercised.
var ctx = context.Background()

type clock struct{ ms atomic.Int64 }

func (c *clock) Now() time.Time          { return time.UnixMilli(c.ms.Load()) }
func (c *clock) advance(d time.Duration) { c.ms.Add(d.Milliseconds()) }

type guard struct {
	gate    sync.Mutex
	host    connectordomain.Host
	current bool
	err     error
	check   func()
}

// WithConnectorCurrent, like the real guard, reads a done request as not
// current once it holds its gate.
func (g *guard) WithConnectorCurrent(c context.Context, host connectordomain.Host, cb func(bool) error) error {
	g.gate.Lock()
	defer g.gate.Unlock()
	if g.check != nil {
		g.check()
	}
	if g.err != nil {
		return g.err
	}
	return cb(g.current && host == g.host && c.Err() == nil)
}
func (g *guard) change(fn func(*guard)) { g.gate.Lock(); defer g.gate.Unlock(); fn(g) }

type journal struct {
	gate                   sync.Mutex
	clock                  *clock
	approval               authority.Approval
	p                      *authority.Participant
	revoked                bool
	revision               uint64
	publishes, withdrawals atomic.Int64
	resumes                atomic.Int64
	// stops are the parents an original Stop withdrew under; stopErr fails one.
	stops                     []string
	stopErr                   error
	publishHook, withdrawHook func()
	publishErr, withdrawErr   error
	preCommitErr              error
	changeResult              func(*repo.ConnectorPublication)
	inSnapshot                atomic.Bool
}

func (j *journal) WithSnapshot(_ context.Context, id string, cb func(port.AccessSnapshot) error) error {
	j.gate.Lock()
	defer j.gate.Unlock()
	j.inSnapshot.Store(true)
	defer j.inSnapshot.Store(false)
	v := port.AccessSnapshot{}
	if j.p != nil && !j.revoked && id == j.p.ParticipantID {
		p, a := j.p.Clone(), j.approval.Clone()
		v.Participant, v.Approval = &p, &a
	}
	return cb(v)
}
func (j *journal) PublishConnector(_ context.Context, v repo.ConnectorLaunch) (repo.ConnectorPublication, error) {
	j.publishes.Add(1)
	if j.publishHook != nil {
		j.publishHook()
	}
	j.gate.Lock()
	defer j.gate.Unlock()
	if j.p != nil || j.revoked {
		return repo.ConnectorPublication{}, errors.New("fixture duplicate/conflict")
	}
	if j.preCommitErr != nil {
		return repo.ConnectorPublication{}, j.preCommitErr
	}
	g, err := authority.Derive(j.approval, v.Admission, j.clock.Now())
	if err != nil {
		return repo.ConnectorPublication{}, err
	}
	p, err := authority.Create(*g, v.Participant)
	if err != nil {
		return repo.ConnectorPublication{}, err
	}
	j.p = p
	j.revision++
	result := repo.ConnectorPublication{Revision: j.revision, OriginalPublished: true, Participant: p.Clone(), Approval: j.approval.Clone()}
	if j.changeResult != nil {
		j.changeResult(&result)
	}
	return result, j.publishErr
}
func (j *journal) WithdrawConnector(_ context.Context, _ string) error {
	j.withdrawals.Add(1)
	if j.withdrawHook != nil {
		j.withdrawHook()
	}
	j.gate.Lock()
	defer j.gate.Unlock()
	if j.withdrawErr != nil {
		return j.withdrawErr
	}
	if j.p == nil {
		return errors.New("fixture participant absent")
	}
	j.revoked = true
	j.revision++
	return nil
}
func (j *journal) ResumeConnector(_ context.Context, v repo.ConnectorLaunch) (repo.ConnectorPublication, error) {
	j.resumes.Add(1)
	j.gate.Lock()
	defer j.gate.Unlock()
	if j.p == nil || j.revoked || j.p.ParticipantID != v.Participant.ParticipantID {
		return repo.ConnectorPublication{}, errors.New("fixture participant not live")
	}
	result := repo.ConnectorPublication{Revision: j.revision, Participant: j.p.Clone(), Approval: j.approval.Clone()}
	if j.changeResult != nil {
		j.changeResult(&result)
	}
	return result, nil
}
func (j *journal) WithdrawConnectorForStop(_ context.Context, parentID, id string) error {
	j.gate.Lock()
	defer j.gate.Unlock()
	j.stops = append(j.stops, parentID+" "+id)
	if j.stopErr != nil {
		return j.stopErr
	}
	j.revoked = true
	j.revision++
	return nil
}
func (j *journal) change(fn func(*journal)) { j.gate.Lock(); defer j.gate.Unlock(); fn(j) }

type fixture struct {
	root    *rootFixture
	owner   *connector.Service
	journal *journal
	guard   *guard
	clock   *clock
	launch  repo.ConnectorLaunch
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	c := &clock{}
	c.ms.Store(1700000000000)
	a := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/work", Access: authority.WriteAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}},
		Capabilities: []authority.Capability{authority.Read, authority.List, authority.Write, authority.Shell}, Network: authority.NoNetwork, Commands: authority.WorkspaceCommands, ExpiresAt: c.Now().Add(time.Hour)}
	l := repo.ConnectorLaunch{Host: connectordomain.Host{ProfileID: "profile", BackendGeneration: "backend", BuildID: "build", RuntimeID: "runtime", LaunchDigest: "digest", ConnectorGeneration: 7},
		Admission: authority.Admission{Identity: authority.Identity{OwnerID: "owner", SessionID: "root-session", TaskID: "root-work-scope", TaskEpoch: 11}, AuthorityID: "root-authority", ComputerID: a.ComputerID, ComputerGeneration: a.Generation,
			Policy: authority.Policy{Workspaces: []authority.Scope{{WorkspaceID: "work", Root: "/work", Mode: authority.Subtree, Access: authority.WriteAccess, Paths: []string{"README.md"}}}, Capabilities: append([]authority.Capability(nil), a.Capabilities...), Network: a.Network, Commands: a.Commands, ExpiresAt: c.Now().Add(time.Second)}},
		Participant: authority.ParticipantAdmission{ParticipantID: "root-participant", Role: authority.Main, MutationOwnership: authority.TaskOwnership}, TurnCorrelation: "root-correlation", Approval: a}
	j := &journal{clock: c, approval: a.Clone(), revision: 1}
	g := &guard{host: l.Host, current: true}
	s, err := connector.New(&sync.Mutex{}, j, g, c, l)
	if err != nil {
		t.Fatal(err)
	}
	return fixture{root: &rootFixture{owner: s, journal: j, clock: c}, owner: s, journal: j, guard: g, clock: c, launch: l}
}

func TestAConnectorNeedsItsJournal(t *testing.T) {
	f := newFixture(t)
	if out, err := connector.New(&sync.Mutex{}, nil, f.guard, f.clock, f.launch); out != nil || err == nil {
		t.Fatal("constructed without a journal", err)
	}
}

func refused(t *testing.T, err error) {
	t.Helper()
	var f *authority.Failure
	if !errors.As(err, &f) || f.Retry != "never" {
		t.Fatalf("want classified no-retry failure, got %v", err)
	}
}

// This fixture models trusted-root composition only. The connector production
// service owns neither this issuer nor sibling application-service dependencies.
type rootFixture struct {
	owner   *connector.Service
	journal repo.ConnectorJournal
	clock   port.Clock
	issuer  *execution.Service
	binding authority.Binding
}

func (r *rootFixture) compose(t *testing.T) {
	t.Helper()
	if r.issuer != nil {
		t.Fatal("root attempted to replace retained issuer")
	}
	ceiling, err := connector.Borrow(r.owner).ExecutionCeiling(ctx)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := connector.Borrow(r.owner).Reconnect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.binding = *binding
	r.issuer, err = execution.New(r.journal, connector.Borrow(r.owner), r.clock, execution.Ceiling{Participant: ceiling.Participant, Approval: ceiling.Approval})
	if err != nil {
		t.Fatal(err)
	}
}

func (r *rootFixture) reconnect() (*execution.Service, error) {
	binding, err := connector.Borrow(r.owner).Reconnect(ctx)
	if err != nil {
		return nil, err
	}
	if r.issuer == nil || *binding != r.binding {
		return nil, errors.New("fixture root admission mismatch")
	}
	return r.issuer, nil
}

func publish(t *testing.T, f fixture) *execution.Service {
	t.Helper()
	if err := connector.Borrow(f.owner).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	f.root.compose(t)
	s, err := f.root.reconnect()
	if err != nil || s == nil {
		t.Fatal(err)
	}
	return s
}
func lease(t *testing.T, s *execution.Service) *execution.Lease {
	t.Helper()
	l, err := admitLease(ctx, s, authority.Read)
	if err != nil || l == nil {
		t.Fatal(err)
	}
	return l
}
func observe(l *execution.Lease) error {
	return l.WithSnapshot(ctx, l.Binding().ParticipantID, func(port.AccessSnapshot) error { return nil })
}

func TestPendingPublicationExactlyOnceAndSameOwnerReconnect(t *testing.T) {
	f := newFixture(t)
	calls := 0
	if err := connector.Borrow(f.owner).WithCurrent(ctx, func(b *authority.Binding) error {
		calls++
		if b != nil {
			t.Fatal("pending positive")
		}
		return nil
	}); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	_, err := connector.Borrow(f.owner).Reconnect(ctx)
	refused(t, err)
	entered, release := make(chan struct{}), make(chan struct{})
	f.journal.publishHook = func() { close(entered); <-release }
	done := make(chan error, 1)
	go func() { done <- connector.Borrow(f.owner).Publish(ctx) }()
	<-entered
	refused(t, connector.Borrow(f.owner).Publish(ctx))
	if err := connector.Borrow(f.owner).WithCurrent(ctx, func(b *authority.Binding) error {
		if b != nil {
			t.Fatal("publishing positive")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	f.root.compose(t)
	s, err := f.root.reconnect()
	if err != nil {
		t.Fatal(err)
	}
	s2, err := f.root.reconnect()
	if err != nil || s != s2 {
		t.Fatal("issuer replaced", err)
	}
	refused(t, connector.Borrow(f.owner).Publish(ctx))
	if f.journal.publishes.Load() != 1 {
		t.Fatal("publication replay")
	}
	b := lease(t, s).Binding()
	if b.SessionID != "root-session" || b.TaskID != "root-work-scope" || b.TaskEpoch != 11 || b.TurnID != "root-correlation" {
		t.Fatal("root correlation changed", b)
	}
	if err := connector.Borrow(f.owner).WithCurrent(ctx, func(b *authority.Binding) error { b.TurnID = "provider-turn"; return nil }); err != nil {
		t.Fatal(err)
	}
	if lease(t, s).Binding() != b {
		t.Fatal("binding aliased")
	}
}

func TestErrorLostReplyAndInvalidReadbackNeverActivateOrReplay(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*journal)
	}{
		{"lost reply after commit", func(j *journal) { j.publishErr = errors.New("lost ACK") }},
		{"known error", func(j *journal) { j.publishErr = authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "fixture") }},
		{"not original", func(j *journal) { j.changeResult = func(v *repo.ConnectorPublication) { v.OriginalPublished = false } }},
		{"unknown revision", func(j *journal) { j.changeResult = func(v *repo.ConnectorPublication) { v.Revision = 0 } }},
		{"conflicting identity", func(j *journal) {
			j.changeResult = func(v *repo.ConnectorPublication) { v.Participant.Grant.TaskEpoch++ }
		}},
		{"conflicting scope", func(j *journal) {
			j.changeResult = func(v *repo.ConnectorPublication) { v.Participant.Grant.Workspaces[0].Root = "/" }
		}},
		{"conflicting policy", func(j *journal) { j.changeResult = func(v *repo.ConnectorPublication) { v.Approval.Generation++ } }},
		{"changed original expiry", func(j *journal) {
			j.changeResult = func(v *repo.ConnectorPublication) {
				v.Participant.Grant.ExpiresAt = v.Participant.Grant.ExpiresAt.Add(time.Second)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			test.change(f.journal)
			refused(t, connector.Borrow(f.owner).Publish(ctx))
			refused(t, connector.Borrow(f.owner).Publish(ctx))
			_, err := connector.Borrow(f.owner).Reconnect(ctx)
			refused(t, err)
			if f.journal.publishes.Load() != 1 {
				t.Fatal("unknown replayed")
			}
		})
	}
}

// Once the journal call was dispatched the publication may have taken effect, so
// a failure after it is never a clean refusal (ADR-0002 section 9). Only an
// error the journal itself classifies as a clean refusal or as unknown keeps its
// own class; an unclassified error (a lost reply) and a readback that does not
// match are unknown with the publication code, and the cause stays reachable.
func TestPublicationFailureAfterDispatchIsUnknownUnlessCleanlyClassified(t *testing.T) {
	const code = "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN"
	lost := errors.New("lost ACK")
	ownUnknown := kernel.New(kernel.Unknown, "FIXTURE_OWN_UNKNOWN")
	refusal := authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "fixture")
	for _, test := range []struct {
		name   string
		change func(*journal)
		kind   kernel.Kind
		code   string
		cause  error
	}{
		{"lost reply", func(j *journal) { j.publishErr = lost }, kernel.Unknown, code, lost},
		{"journal's own unknown", func(j *journal) { j.publishErr = ownUnknown }, kernel.Unknown, "", ownUnknown},
		{"journal's clean refusal before the write", func(j *journal) { j.preCommitErr = refusal }, kernel.Refused, "COMPUTER_APPROVAL_NOT_FOUND", refusal},
		{"refusal contradicting an acknowledged write", func(j *journal) { j.publishErr = refusal }, kernel.Unknown, code, refusal},
		{"lost reply with an acknowledged but unverifiable write", func(j *journal) {
			j.publishErr = lost
			j.changeResult = func(v *repo.ConnectorPublication) { v.Revision = 0 }
		}, kernel.Unknown, code, lost},
		{"not original", func(j *journal) { j.changeResult = func(v *repo.ConnectorPublication) { v.OriginalPublished = false } }, kernel.Unknown, code, nil},
		{"unknown revision", func(j *journal) { j.changeResult = func(v *repo.ConnectorPublication) { v.Revision = 0 } }, kernel.Unknown, code, nil},
		{"conflicting identity", func(j *journal) {
			j.changeResult = func(v *repo.ConnectorPublication) { v.Participant.Grant.TaskEpoch++ }
		}, kernel.Unknown, code, nil},
		{"conflicting policy", func(j *journal) { j.changeResult = func(v *repo.ConnectorPublication) { v.Approval.Generation++ } }, kernel.Unknown, code, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			test.change(f.journal)
			err := connector.Borrow(f.owner).Publish(ctx)
			var failure *authority.Failure
			if test.code != "" && (!errors.As(err, &failure) || failure.Retry != "never" || failure.Code != test.code) {
				t.Fatalf("want first failure %s, got %v", test.code, err)
			}
			if got := kernel.Of(err); got != test.kind {
				t.Fatalf("classified %v, want %v: %v", got, test.kind, err)
			}
			if test.cause != nil && !errors.Is(err, test.cause) {
				t.Fatal("cause is no longer reachable", err)
			}
			if f.journal.publishes.Load() != 1 {
				t.Fatal("publication replayed")
			}
		})
	}
}

// A guard that fails after the original publication was acknowledged cannot
// undo the participant, so it is unknown too. Resume writes nothing: an
// unclassified read failure and a readback that does not match stay refusals.
func TestPublicationFailureAfterAcknowledgementAndResumeClassification(t *testing.T) {
	f := newFixture(t)
	var calls int
	f.guard.check = func() {
		calls++
		if calls == 2 {
			f.guard.current = false
		}
	}
	err := connector.Borrow(f.owner).Publish(ctx)
	var failure *authority.Failure
	if !errors.As(err, &failure) || failure.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" || kernel.Of(err) != kernel.Unknown {
		t.Fatal("late guard loss after an acknowledged publication was not unknown", err)
	}

	lost := errors.New("lost resume reply")
	g := newFixture(t)
	r := &lostResumeJournal{journal: g.journal, err: lost}
	owner, err := connector.New(&sync.Mutex{}, r, g.guard, g.clock, g.launch)
	if err != nil {
		t.Fatal(err)
	}
	err = connector.Borrow(owner).Resume(ctx)
	if kernel.Of(err) != kernel.Refused || errors.As(err, &failure) && failure.Code == "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" {
		t.Fatal("a read-only resume failure claimed a possible publication", err)
	}
	own := kernel.New(kernel.Unknown, "FIXTURE_OWN_UNKNOWN")
	k := newFixture(t)
	r = &lostResumeJournal{journal: k.journal, err: own}
	if owner, err = connector.New(&sync.Mutex{}, r, k.guard, k.clock, k.launch); err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(owner).Resume(ctx); err != error(own) {
		t.Fatal("a marked unknown resume error was reclassified", err)
	}

	h := newFixture(t)
	publish(t, h)
	r = &lostResumeJournal{journal: h.journal}
	h.journal.changeResult = func(v *repo.ConnectorPublication) { v.OriginalPublished = true }
	owner, err = connector.New(&sync.Mutex{}, r, h.guard, h.clock, h.launch)
	if err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(owner).Resume(ctx); kernel.Of(err) != kernel.Refused {
		t.Fatal("resume readback mismatch stopped being a refusal", err)
	}
}

type lostResumeJournal struct {
	*journal
	err error
}

func (j *lostResumeJournal) ResumeConnector(c context.Context, v repo.ConnectorLaunch) (repo.ConnectorPublication, error) {
	if j.err != nil {
		return repo.ConnectorPublication{}, j.err
	}
	return j.journal.ResumeConnector(c, v)
}

func TestReconstructedOwnerDoesNotRestorePersistedLiveness(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		f := newFixture(t)
		publish(t, f)
		l := f.launch
		if conflict {
			l.Admission.TaskEpoch++
		}
		other, err := connector.New(&sync.Mutex{}, f.journal, f.guard, f.clock, l)
		if err != nil {
			t.Fatal(err)
		}
		_, err = connector.Borrow(other).Reconnect(ctx)
		refused(t, err)
		refused(t, connector.Borrow(other).Publish(ctx))
		_, err = connector.Borrow(other).Reconnect(ctx)
		refused(t, err)
	}
}

func TestWithdrawalNegativeBeforePersistenceAndLateCommitStaysUnavailable(t *testing.T) {
	f := newFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	f.journal.publishHook = func() { close(entered); <-release }
	done := make(chan error, 1)
	go func() { done <- connector.Borrow(f.owner).Publish(ctx) }()
	<-entered
	f.journal.withdrawHook = func() {
		_, err := connector.Borrow(f.owner).Reconnect(ctx)
		refused(t, err) // No owner gate held by journal call.
	}
	refused(t, connector.Borrow(f.owner).Withdraw(ctx)) // Publication has not yet reached the journal.
	close(release)
	// The withdrawal fenced the owner, but the journal acknowledged the late
	// write, so the publication outcome is unknown, never a clean refusal.
	if late := <-done; kernel.Of(late) != kernel.Unknown {
		t.Fatal("late acknowledged commit under a fence was not unknown", late)
	}
	if f.journal.p == nil {
		t.Fatal("fixture did not model late commit")
	}
	_, err := connector.Borrow(f.owner).Reconnect(ctx)
	refused(t, err)
	refused(t, connector.Borrow(f.owner).Publish(ctx))
	refused(t, connector.Borrow(f.owner).Withdraw(ctx))
	if f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 1 {
		t.Fatal("late commit replayed")
	}
}

func TestWithdrawalFailureAndRevokedParticipantRefuseExistingLease(t *testing.T) {
	for _, failed := range []bool{false, true} {
		f := newFixture(t)
		l := lease(t, publish(t, f))
		f.journal.withdrawHook = func() { refused(t, observe(l)) } // Negative before store IO; no lock inversion.
		if failed {
			f.journal.withdrawErr = errors.New("withdraw lost ACK")
		}
		err := connector.Borrow(f.owner).Withdraw(ctx)
		if failed {
			refused(t, err)
		} else if err != nil {
			t.Fatal(err)
		}
		refused(t, observe(l))
		_, err = connector.Borrow(f.owner).Reconnect(ctx)
		refused(t, err)
		if f.journal.withdrawals.Load() != 1 {
			t.Fatal("revocation replay")
		}
	}
	f := newFixture(t)
	s := publish(t, f)
	l := lease(t, s)
	f.journal.change(func(j *journal) { j.revoked = true })
	refused(t, observe(l))
	_, err := admitLease(ctx, s, authority.Read)
	refused(t, err)
}

func TestHostAndSettingsFenceCannotRecoverSameOwner(t *testing.T) {
	changes := []func(*guard){
		func(g *guard) { g.host.ProfileID += "-other" }, func(g *guard) { g.host.BackendGeneration += "-other" },
		func(g *guard) { g.host.BuildID += "-other" }, func(g *guard) { g.host.RuntimeID += "-other" },
		func(g *guard) { g.host.LaunchDigest += "-other" }, func(g *guard) { g.host.ConnectorGeneration++ },
		func(g *guard) { g.current = false }, func(g *guard) { g.err = errors.New("settings fence unavailable") },
	}
	for i, change := range changes {
		t.Run(time.Duration(i).String(), func(t *testing.T) {
			f := newFixture(t)
			s := publish(t, f)
			l := lease(t, s)
			f.guard.change(change)
			refused(t, observe(l))
			f.guard.change(func(g *guard) { g.host = f.launch.Host; g.current = true; g.err = nil })
			_, err := connector.Borrow(f.owner).Reconnect(ctx)
			refused(t, err)
			refused(t, observe(l))
		})
	}
}

func TestImmutableSealAndTimeOnlyRenewalUseExistingLease(t *testing.T) {
	f := newFixture(t)
	f.launch.Admission.Workspaces[0].Paths[0] = "untrusted"
	f.launch.Approval.Workspaces[0].Root = "/"
	s := publish(t, f)
	old := lease(t, s)
	deadline := old.Deadline()
	original := old.Participant()
	f.clock.advance(2 * time.Second) // Original persisted participant has expired.
	f.journal.change(func(j *journal) { j.approval.ExpiresAt = j.approval.ExpiresAt.Add(time.Hour) })
	s2, err := f.root.reconnect()
	if err != nil || s != s2 {
		t.Fatal(err)
	}
	next := lease(t, s2)
	if !next.Deadline().After(deadline) || !old.Deadline().Equal(deadline) || !authority.SameParticipantCeiling(next.Participant(), original) {
		t.Fatal("lease seal/deadline changed")
	}
	if err := observe(old); err != nil {
		t.Fatal(err)
	}
	f.journal.change(func(j *journal) {
		if !j.p.Grant.ExpiresAt.Equal(time.UnixMilli(1700000001000)) {
			t.Fatal("journal renewed")
		}
	})
	if !reflect.DeepEqual(next.Participant().Grant.Workspaces[0].Paths, []string{"README.md"}) {
		t.Fatal("constructor aliased scope")
	}
	f.clock.advance(13 * time.Second)
	refused(t, observe(old))
	f.journal.change(func(j *journal) { j.approval.Workspaces[0].Root = "/" })
	_, err = admitLease(ctx, s, authority.Read)
	refused(t, err)
	refused(t, observe(next))
}

type reader struct {
	files.Unasked
	hook  func()
	reads int
}

func (r *reader) Read(context.Context, store.ReadRequest) (*store.ReadResponse, error) {
	r.reads++
	if r.hook != nil {
		r.hook()
	}
	return &store.ReadResponse{Text: "fixture secret", Bytes: 14}, nil
}
func (*reader) List(context.Context, store.ListRequest) (*store.ListResponse, error) {
	return nil, errors.New("unused fixture")
}
func TestFinalDisclosureUsesOneExistingExecutionLease(t *testing.T) {
	for _, fence := range []bool{false, true} {
		f := newFixture(t)
		l := lease(t, publish(t, f))
		b := l.Binding()
		r := &reader{hook: func() {
			if fence {
				f.guard.change(func(g *guard) { g.current = false })
			} else if err := connector.Borrow(f.owner).Withdraw(ctx); err != nil {
				t.Fatal(err)
			}
		}}
		w := workspace.New(l, r, f.clock)
		out, err := w.Read(ctx, workspace.ReadQuery{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: "provider-body-is-only-correlation", WorkspaceID: "work", RelativePath: "README.md"})
		if out != nil || r.reads != 1 {
			t.Fatal("refused bytes disclosed or IO replayed")
		}
		refused(t, err)
	}
}

func TestAccessBeforeOwnerGateAndDisclosureSerializesWithdrawal(t *testing.T) {
	f := newFixture(t)
	l := lease(t, publish(t, f))
	f.guard.change(func(g *guard) {
		g.check = func() {
			if !f.journal.inSnapshot.Load() {
				t.Error("owner entered before access snapshot")
			}
		}
	})
	entered, release := make(chan struct{}), make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		finished <- l.WithSnapshot(ctx, l.Binding().ParticipantID, func(port.AccessSnapshot) error { close(entered); <-release; return nil })
	}()
	<-entered
	started, done := make(chan struct{}), make(chan error, 1)
	go func() { close(started); done <- connector.Borrow(f.owner).Withdraw(ctx) }()
	<-started
	select {
	case err := <-done:
		t.Fatal("withdrawal crossed disclosure", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	refused(t, observe(l))
}

func TestMissingGuardAndCancelledPublicationFailClosed(t *testing.T) {
	f := newFixture(t)
	for _, makeOwner := range []func() (*connector.Service, error){
		func() (*connector.Service, error) { return connector.New(nil, f.journal, f.guard, f.clock, f.launch) },
		func() (*connector.Service, error) {
			return connector.New(&sync.Mutex{}, nil, f.guard, f.clock, f.launch)
		},
		func() (*connector.Service, error) {
			return connector.New(&sync.Mutex{}, f.journal, nil, f.clock, f.launch)
		},
		func() (*connector.Service, error) {
			return connector.New(&sync.Mutex{}, f.journal, f.guard, nil, f.launch)
		},
	} {
		s, err := makeOwner()
		if s != nil {
			t.Fatal("missing dependency accepted")
		}
		refused(t, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	refused(t, connector.Borrow(f.owner).Publish(cancelled))
	refused(t, connector.Borrow(f.owner).Publish(ctx))
	if f.journal.publishes.Load() != 0 {
		t.Fatal("cancelled dispatch")
	}
}

type guardFunc func(context.Context, connectordomain.Host, func(bool) error) error

func (f guardFunc) WithConnectorCurrent(c context.Context, h connectordomain.Host, cb func(bool) error) error {
	return f(c, h, cb)
}

func TestBrokenGuardCallbacksFailClosedWithoutDuplicateInspection(t *testing.T) {
	for _, kind := range []string{"silent", "double", "swallowed", "error after callback"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			var broken atomic.Bool
			g := guardFunc(func(_ context.Context, _ connectordomain.Host, cb func(bool) error) error {
				if !broken.Load() {
					return cb(true)
				}
				switch kind {
				case "silent":
					return nil
				case "double":
					_ = cb(true)
					_ = cb(true)
					return nil
				case "swallowed":
					_ = cb(false)
					return nil
				default:
					_ = cb(true)
					return errors.New("guard failed after callback")
				}
			})
			s, err := connector.New(&sync.Mutex{}, f.journal, g, f.clock, f.launch)
			if err != nil {
				t.Fatal(err)
			}
			if err := connector.Borrow(s).Publish(ctx); err != nil {
				t.Fatal(err)
			}
			broken.Store(true)
			calls := 0
			refused(t, connector.Borrow(s).WithCurrent(ctx, func(*authority.Binding) error { calls++; return nil }))
			if calls > 1 {
				t.Fatal("consumer inspected twice")
			}
			broken.Store(false)
			_, err = connector.Borrow(s).Reconnect(ctx)
			refused(t, err)
		})
	}
}

func TestGuardFenceDuringPublicationCannotActivate(t *testing.T) {
	f := newFixture(t)
	f.journal.publishHook = func() { f.guard.change(func(g *guard) { g.current = false }) }
	refused(t, connector.Borrow(f.owner).Publish(ctx))
	f.guard.change(func(g *guard) { g.current = true })
	_, err := connector.Borrow(f.owner).Reconnect(ctx)
	refused(t, err)
	refused(t, connector.Borrow(f.owner).Publish(ctx))
	if f.journal.publishes.Load() != 1 {
		t.Fatal("stale host replayed")
	}

	f = newFixture(t)
	f.guard.change(func(g *guard) { g.current = false })
	refused(t, connector.Borrow(f.owner).Publish(ctx))
	if f.journal.publishes.Load() != 0 {
		t.Fatal("stale host published")
	}
}

func TestConsumerRefusalDoesNotWithdrawCurrentOwner(t *testing.T) {
	f := newFixture(t)
	s := publish(t, f)
	_, err := admitLease(ctx, s, authority.NetworkUse)
	refused(t, err)
	if err := observe(lease(t, s)); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("consumer result")
	if err := connector.Borrow(f.owner).WithCurrent(ctx, func(*authority.Binding) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatal("consumer error lost", err)
	}
	if _, err := connector.Borrow(f.owner).Reconnect(ctx); err != nil {
		t.Fatal("consumer refusal withdrew owner", err)
	}
}

func TestConcurrentPublicationHasOneOriginalAttempt(t *testing.T) {
	f := newFixture(t)
	start := make(chan struct{})
	var wg sync.WaitGroup
	var known atomic.Int64
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := connector.Borrow(f.owner).Publish(ctx); err == nil {
				known.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if known.Load() != 1 || f.journal.publishes.Load() != 1 {
		t.Fatal("duplicate original", known.Load(), f.journal.publishes.Load())
	}
	if _, err := connector.Borrow(f.owner).Reconnect(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestExecutionCeilingRequiresPublicationAndReturnsIndependentValues(t *testing.T) {
	f := newFixture(t)
	if ceiling, err := connector.Borrow(f.owner).ExecutionCeiling(ctx); ceiling != nil || err == nil {
		t.Fatal("pending owner exported ceiling", err)
	}
	f.journal.publishHook = func() {
		if ceiling, err := connector.Borrow(f.owner).ExecutionCeiling(ctx); ceiling != nil || err == nil {
			t.Fatal("publishing owner exported ceiling", err)
		}
	}
	s := publish(t, f)
	original, err := connector.Borrow(f.owner).ExecutionCeiling(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copy, err := connector.Borrow(f.owner).ExecutionCeiling(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copy.Participant.Grant.Workspaces[0].Paths[0] = "other"
	copy.Participant.Grant.Capabilities[0] = authority.NetworkUse
	copy.Approval.Workspaces[0].Root = "/"
	copy.Approval.Capabilities[0] = authority.NetworkUse
	current, err := connector.Borrow(f.owner).ExecutionCeiling(ctx)
	if err != nil || !reflect.DeepEqual(original, current) {
		t.Fatal("exported ceiling mutated owner", err)
	}
	binding, err := connector.Borrow(f.owner).Reconnect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	binding.TaskID = "provider-thread"
	binding.TurnID = "provider-turn"
	retained, err := f.root.reconnect()
	if err != nil || retained != s {
		t.Fatal("reconnect replaced root issuer or aliased binding", err)
	}
	l := lease(t, retained)
	if !authority.SameParticipantCeiling(l.Participant(), original.Participant) {
		t.Fatal("exported ceiling mutated issuer")
	}
	if err := connector.Borrow(f.owner).Withdraw(ctx); err != nil {
		t.Fatal(err)
	}
	if ceiling, err := connector.Borrow(f.owner).ExecutionCeiling(ctx); ceiling != nil || err == nil {
		t.Fatal("withdrawn owner exported ceiling", err)
	}
	refused(t, observe(l))
}

type observedGate struct {
	mutex sync.Mutex
	held  atomic.Bool
}

func (g *observedGate) Lock()   { g.mutex.Lock(); g.held.Store(true) }
func (g *observedGate) Unlock() { g.held.Store(false); g.mutex.Unlock() }

func TestInjectedGateProtectsInspectionAndReleasesBeforeJournalCalls(t *testing.T) {
	f := newFixture(t)
	gate := &observedGate{}
	owner, err := connector.New(gate, f.journal, f.guard, f.clock, f.launch)
	if err != nil {
		t.Fatal(err)
	}
	f.guard.check = func() {
		if !gate.held.Load() {
			t.Fatal("guard entered outside injected gate")
		}
	}
	f.journal.publishHook = func() {
		if gate.held.Load() {
			t.Fatal("publication under owner gate")
		}
	}
	f.journal.withdrawHook = func() {
		if gate.held.Load() {
			t.Fatal("withdrawal persistence under owner gate")
		}
	}
	if err := connector.Borrow(owner).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	calls := 0
	if err := connector.Borrow(owner).WithCurrent(ctx, func(b *authority.Binding) error {
		calls++
		if b == nil || !gate.held.Load() {
			t.Fatal("inspection outside injected gate")
		}
		return nil
	}); err != nil || calls != 1 {
		t.Fatal("inspection count", calls, err)
	}
	if err := connector.Borrow(owner).Withdraw(ctx); err != nil {
		t.Fatal(err)
	}
	if gate.held.Load() {
		t.Fatal("injected gate left held")
	}
}

// Release ends liveness without a journal write, only after a known publication.
// A later owner with the same launch Resumes the same live participant read-only;
// time alone may differ. A revoked participant or a fresh publication readback
// presented as a resume leaves the new owner unavailable.
func TestConnectorReleaseThenResumeKeepsOneParticipant(t *testing.T) {
	f := newFixture(t)
	r := f.journal
	if err := connector.Borrow(f.owner).Release(ctx); err == nil {
		t.Fatal("released before a known publication")
	}
	first, err := connector.New(&sync.Mutex{}, r, f.guard, f.clock, f.launch)
	if err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(first).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(first).Release(ctx); err != nil || f.journal.withdrawals.Load() != 0 || f.journal.revoked {
		t.Fatal("release wrote or revoked", err)
	}
	if _, err = connector.Borrow(first).Reconnect(ctx); err == nil {
		t.Fatal("released owner stayed live")
	}
	if err = connector.Borrow(first).Release(ctx); err == nil {
		t.Fatal("released twice")
	}
	f.clock.advance(time.Minute) // renewal changes time, not the seal
	launch := f.launch
	launch.TurnCorrelation = "next-correlation"
	launch.Admission.Policy.ExpiresAt = f.clock.Now().Add(time.Second)
	second, err := connector.New(&sync.Mutex{}, r, f.guard, f.clock, launch)
	if err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(second).Resume(ctx); err != nil || f.journal.publishes.Load() != 1 || r.resumes.Load() != 1 {
		t.Fatal("resume", err, f.journal.publishes.Load(), r.resumes.Load())
	}
	binding, err := connector.Borrow(second).Reconnect(ctx)
	if err != nil || binding.ParticipantID != f.launch.Participant.ParticipantID || binding.TurnID != "next-correlation" {
		t.Fatal("resumed binding", binding, err)
	}
	if err = connector.Borrow(second).Withdraw(ctx); err != nil || !f.journal.revoked {
		t.Fatal("withdraw of a resumed owner did not revoke", err)
	}
	third, err := connector.New(&sync.Mutex{}, r, f.guard, f.clock, launch)
	if err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(third).Resume(ctx); err == nil {
		t.Fatal("revoked participant resumed")
	}
	if _, err = connector.Borrow(third).Reconnect(ctx); err == nil {
		t.Fatal("failed resume exposed liveness")
	}

	g := newFixture(t)
	if err = connector.Borrow(g.owner).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	g.journal.changeResult = func(v *repo.ConnectorPublication) { v.OriginalPublished = true }
	crossed, err := connector.New(&sync.Mutex{}, g.journal, g.guard, g.clock, g.launch)
	if err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(crossed).Resume(ctx); err == nil {
		t.Fatal("original publication readback accepted as a resume")
	}
	// A failed resume is one attempt: this owner neither resumes again nor
	// publishes the participant anew.
	resumes := g.journal.resumes.Load()
	if connector.Borrow(crossed).Resume(ctx) == nil || connector.Borrow(crossed).Publish(ctx) == nil ||
		g.journal.resumes.Load() != resumes || g.journal.publishes.Load() != 1 {
		t.Fatal("a failed resume was repeated", g.journal.resumes.Load(), g.journal.publishes.Load())
	}
}

// A failed original Stop withdrawal is the owner's only one: neither a second
// Stop nor the ordinary withdrawal reaches the journal after it.
func TestAFailedOriginalStopWithdrawalNeverFallsBackToTheOrdinaryOne(t *testing.T) {
	for name, failure := range map[string]error{"failed": authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store"), "succeeded": nil} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			publish(t, f)
			f.journal.stopErr = failure
			if err := connector.Borrow(f.owner).WithdrawOriginalStop(ctx, "parent"); !errors.Is(err, failure) {
				t.Fatal(err)
			}
			refused(t, connector.Borrow(f.owner).WithdrawOriginalStop(ctx, "parent"))
			refused(t, connector.Borrow(f.owner).Withdraw(ctx))
			refused(t, connector.Borrow(f.owner).Release(ctx))
			if want := []string{"parent " + f.launch.Participant.ParticipantID}; !slices.Equal(f.journal.stops, want) || f.journal.withdrawals.Load() != 0 {
				t.Fatal("withdrawals", f.journal.stops, f.journal.withdrawals.Load())
			}
		})
	}
}

// A withdrawal that fences the owner while the journal call runs cannot turn an
// acknowledged write into a refusal, even when a refusal comes with it.
func TestFencedPublicationWithAcknowledgedWriteIsUnknownDespiteRefusal(t *testing.T) {
	f := newFixture(t)
	refusal := authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "fixture")
	f.journal.publishErr = refusal
	entered, release := make(chan struct{}), make(chan struct{})
	f.journal.publishHook = func() { close(entered); <-release }
	done := make(chan error, 1)
	go func() { done <- connector.Borrow(f.owner).Publish(ctx) }()
	<-entered
	refused(t, connector.Borrow(f.owner).Withdraw(ctx))
	close(release)
	err := <-done
	var first *authority.Failure
	if kernel.Of(err) != kernel.Unknown || !errors.Is(err, refusal) || !errors.As(err, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" {
		t.Fatal("fenced acknowledged write became a refusal", err)
	}
}

func TestCancellationWhileTheGuardWaitsRevokesNothing(t *testing.T) {
	f := newFixture(t)
	if err := connector.Borrow(f.owner).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	f.guard.check = cancel
	inspected := false
	err := connector.Borrow(f.owner).WithCurrent(c, func(*authority.Binding) error { inspected = true; return nil })
	var failure *authority.Failure
	if !errors.As(err, &failure) || failure.Code != "WORKSPACE_REQUEST_CANCELLED" || failure.Source != "native-workspace" || inspected {
		t.Fatal("cancelled request", inspected, err)
	}
	f.guard.check = nil
	if binding, err := connector.Borrow(f.owner).Reconnect(ctx); err != nil || binding == nil {
		t.Fatal("a cancelled request revoked the live owner", err)
	}
	// Lost host authority stays terminal, whoever asks.
	f.guard.change(func(g *guard) { g.current = false })
	refused(t, connector.Borrow(f.owner).WithCurrent(ctx, func(*authority.Binding) error { return nil }))
	f.guard.change(func(g *guard) { g.current = true })
	refused(t, connector.Borrow(f.owner).WithCurrent(ctx, func(*authority.Binding) error { return nil }))
}

// A cancellation never hides a host lost in the same check.
func TestCancellationDoesNotHideALostHost(t *testing.T) {
	f := newFixture(t)
	if err := connector.Borrow(f.owner).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	f.guard.check = func() { cancel(); f.guard.current = false }
	refused(t, connector.Borrow(f.owner).WithCurrent(c, func(*authority.Binding) error { t.Fatal("inspected"); return nil }))
	f.guard.check = nil
	f.guard.change(func(g *guard) { g.current = true })
	if binding, err := connector.Borrow(f.owner).Reconnect(ctx); err == nil || binding != nil {
		t.Fatal("a lost host was reopened")
	}
}

// A publication is the opposite case: one cancelled under the guard never
// becomes a live owner.
func TestCancelledPublicationUnderTheGuardStaysClosed(t *testing.T) {
	f := newFixture(t)
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	f.guard.check = cancel
	refused(t, connector.Borrow(f.owner).Publish(c))
	f.guard.check = nil
	if f.journal.publishes.Load() != 0 {
		t.Fatal("cancelled dispatch")
	}
	refused(t, connector.Borrow(f.owner).Publish(ctx))
}

// admitLease is one Admit of kind; a lease beside a refusal stays visible.
func admitLease(ctx context.Context, s *execution.Service, kind authority.Capability) (*execution.Lease, error) {
	out, err := s.Admit(ctx, execution.AdmitQuery{Kind: kind})
	if out == nil {
		return nil, err
	}
	return out.Lease, err
}

// The callback is the disclosure: it runs exactly once while both the owner
// gate and the host guard are held, pending and active alike.
func TestWithCurrentInspectsOnceUnderTheOwnerAndHostGates(t *testing.T) {
	f := newFixture(t)
	gate := &sync.Mutex{}
	s, err := connector.New(gate, f.journal, f.guard, f.clock, f.launch)
	if err != nil {
		t.Fatal(err)
	}
	inspect := func(wantBound bool) {
		t.Helper()
		calls := 0
		if out, err := s.WithCurrent(ctx, connector.WithCurrentCommand{Inspect: func(b *authority.Binding) error {
			calls++
			if gate.TryLock() || f.guard.gate.TryLock() {
				t.Fatal("inspected outside a gate")
			}
			if (b != nil) != wantBound {
				t.Fatal("binding presence", b)
			}
			return nil
		}}); err != nil || out == nil || calls != 1 {
			t.Fatal(out, err, calls)
		}
		if !gate.TryLock() {
			t.Fatal("owner gate kept")
		}
		gate.Unlock()
	}
	inspect(false)
	if err := connector.Borrow(s).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	inspect(true)
}

// An absent callback or owner is refused before anything is judged, and the
// refusal revokes nothing.
func TestWithCurrentRefusesAnAbsentCallbackOrOwner(t *testing.T) {
	f := newFixture(t)
	publish(t, f)
	out, err := f.owner.WithCurrent(ctx, connector.WithCurrentCommand{})
	refused(t, err)
	var missing *connector.Service
	absent, err := missing.WithCurrent(ctx, connector.WithCurrentCommand{Inspect: func(*authority.Binding) error { t.Fatal("inspected"); return nil }})
	refused(t, err)
	if out != nil || absent != nil {
		t.Fatal("result beside refusal", out, absent)
	}
	if _, err := connector.Borrow(f.owner).Reconnect(ctx); err != nil {
		t.Fatal("a refused call withdrew the owner", err)
	}
}
