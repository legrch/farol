package connector_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/tests/support/computerfixture"
	"github.com/legrch/farol/tests/support/files"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

// Offline policy fixtures only. No native filesystem, host, process, transport,
// authentication, app, provider or actual connector lifecycle is exercised.
var ctx = context.Background()

type testClock struct {
	ms atomic.Int64
}

func (c *testClock) Now() time.Time {
	return time.UnixMilli(c.ms.Load())
}
func (c *testClock) advance(d time.Duration) {
	c.ms.Add(d.Milliseconds())
}

type guard struct {
	gate    sync.Mutex
	host    connector.Host
	current bool
	err     error
	check   func()
}

// WithConnectorCurrent, like the real guard, reads a done request as not
// current once it holds its gate.
func (g *guard) WithConnectorCurrent(c context.Context, params capabilityport.WithConnectorCurrentParams) error {
	host := params.Host
	cb := params.Inspect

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
func (g *guard) change(fn func(*guard)) {
	g.gate.Lock()
	defer g.gate.Unlock()
	fn(g)
}

type journal struct {
	gate        sync.Mutex
	clock       *testClock
	approval    authority.Approval
	p           *authority.Participant
	revoked     bool
	revision    uint64
	publishes   atomic.Int64
	withdrawals atomic.Int64
	resumes     atomic.Int64
	// stops are the parents an original Stop withdrew under; stopErr fails one.
	stops        []string
	stopErr      error
	publishHook  func()
	withdrawHook func()
	publishErr   error
	withdrawErr  error
	preCommitErr error
	changeResult func(*capabilityport.ConnectorPublication)
	inSnapshot   atomic.Bool
}

func (j *journal) WithSnapshot(_ context.Context, params repoport.WithSnapshotParams) error {
	id := params.ParticipantID
	cb := params.Inspect

	j.gate.Lock()
	defer j.gate.Unlock()
	j.inSnapshot.Store(true)
	defer j.inSnapshot.Store(false)
	v := authority.Snapshot{}
	if j.p != nil && !j.revoked && id == j.p.ParticipantID {
		p, a := j.p.Clone(), j.approval.Clone()
		v.Participant, v.Approval = &p, &a
	}
	return cb(v)
}
func (j *journal) PublishConnector(_ context.Context, v capabilityport.ConnectorLaunch) (capabilityport.ConnectorPublication, error) {
	j.publishes.Add(1)
	if j.publishHook != nil {
		j.publishHook()
	}
	j.gate.Lock()
	defer j.gate.Unlock()
	if j.p != nil || j.revoked {
		return capabilityport.ConnectorPublication{}, errors.New("fixture duplicate/conflict")
	}
	if j.preCommitErr != nil {
		return capabilityport.ConnectorPublication{}, j.preCommitErr
	}
	g, err := authority.Derive(j.approval, v.Admission, j.clock.Now())
	if err != nil {
		return capabilityport.ConnectorPublication{}, err
	}
	p, err := authority.Create(*g, v.Participant)
	if err != nil {
		return capabilityport.ConnectorPublication{}, err
	}
	j.p = p
	j.revision++
	result := capabilityport.ConnectorPublication{
		Revision:          j.revision,
		OriginalPublished: true,
		Participant:       p.Clone(),
		Approval:          j.approval.Clone(),
	}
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
func (j *journal) ResumeConnector(_ context.Context, v capabilityport.ConnectorLaunch) (capabilityport.ConnectorPublication, error) {
	j.resumes.Add(1)
	j.gate.Lock()
	defer j.gate.Unlock()
	if j.p == nil || j.revoked || j.p.ParticipantID != v.Participant.ParticipantID {
		return capabilityport.ConnectorPublication{}, errors.New("fixture participant not live")
	}
	result := capabilityport.ConnectorPublication{
		Revision:    j.revision,
		Participant: j.p.Clone(),
		Approval:    j.approval.Clone(),
	}
	if j.changeResult != nil {
		j.changeResult(&result)
	}
	return result, nil
}
func (j *journal) WithdrawConnectorForStop(_ context.Context, params capabilityport.WithdrawConnectorForStopParams) error {
	parentID := params.ParentID
	id := params.ParticipantID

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
func (j *journal) change(fn func(*journal)) {
	j.gate.Lock()
	defer j.gate.Unlock()
	fn(j)
}

type fixture struct {
	root    *rootFixture
	owner   *connectorcap.Capability
	journal *journal
	guard   *guard
	clock   *testClock
	launch  capabilityport.ConnectorLaunch
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	c := &testClock{}
	c.ms.Store(1700000000000)
	a := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 3,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        "/work",
			Access:      authority.WriteAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
		}},
		Capabilities: []authority.Capability{authority.Read, authority.List, authority.Write, authority.Shell},
		Network:      authority.NoNetwork,
		Commands:     authority.WorkspaceCommands,
		ExpiresAt:    c.Now().Add(time.Hour),
	}
	l := capabilityport.ConnectorLaunch{
		Host: connector.Host{
			Client:              identity.ChatGPT,
			ProfileID:           "profile",
			BackendGeneration:   "backend",
			BuildID:             "build",
			RuntimeID:           "runtime",
			LaunchDigest:        "digest",
			ConnectorGeneration: 7,
		},
		Admission: authority.Admission{
			Identity: authority.Identity{
				OwnerID:   "owner",
				SessionID: "root-session",
				TaskID:    "root-work-scope",
				TaskEpoch: 11,
			},
			AuthorityID:        "root-authority",
			ComputerID:         a.ComputerID,
			ComputerGeneration: a.Generation,
			Policy: authority.Policy{
				Workspaces: []authority.Scope{{
					WorkspaceID: "work",
					Root:        "/work",
					Mode:        authority.Subtree,
					Access:      authority.WriteAccess,
					Paths:       []string{"README.md"},
				}},
				Capabilities: append([]authority.Capability(nil), a.Capabilities...),
				Network:      a.Network,
				Commands:     a.Commands,
				ExpiresAt:    c.Now().Add(time.Second),
			},
		},
		Participant: authority.ParticipantAdmission{
			ParticipantID:     "root-participant",
			Role:              authority.Main,
			MutationOwnership: authority.TaskOwnership,
		},
		TurnCorrelation: "root-correlation",
		Approval:        a,
	}
	j := &journal{
		clock:    c,
		approval: a.Clone(),
		revision: 1,
	}
	g := &guard{
		host:    l.Host,
		current: true,
	}
	s, err := connectorcap.New(&sync.Mutex{}, j, g, c, l)
	if err != nil {
		t.Fatal(err)
	}
	return fixture{
		root: &rootFixture{
			owner:   s,
			journal: j,
			clock:   c,
		},
		owner:   s,
		journal: j,
		guard:   g,
		clock:   c,
		launch:  l,
	}
}

func TestAConnectorNeedsItsJournal(t *testing.T) {
	f := newFixture(t)
	if out, err := connectorcap.New(&sync.Mutex{}, nil, f.guard, f.clock, f.launch); out != nil || err == nil {
		t.Fatal("constructed without a journal", err)
	}
}

func refused(t *testing.T, err error) {
	t.Helper()
	var f *domain.AuthorityFailure
	if !errors.As(err, &f) || f.Retry != "never" {
		t.Fatalf("want classified no-retry failure, got %v", err)
	}
}

// This fixture models trusted-root composition only. The connector production
// service owns neither this issuer nor sibling application-service dependencies.
type rootFixture struct {
	owner   *connectorcap.Capability
	journal capabilityport.ConnectorJournal
	clock   clock.Clock
	issuer  *executioncap.Capability
	binding authority.Binding
}

func (r *rootFixture) compose(t *testing.T) {
	t.Helper()
	if r.issuer != nil {
		t.Fatal("root attempted to replace retained issuer")
	}
	ceiling, err := r.owner.ExecutionCeiling(ctx)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := r.owner.Reconnect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.binding = *binding
	r.issuer, err = executioncap.New(r.journal, r.owner, r.clock, connector.ExecutionCeiling{
		Participant: ceiling.Participant,
		Approval:    ceiling.Approval,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (r *rootFixture) reconnect() (*executioncap.Capability, error) {
	binding, err := r.owner.Reconnect(ctx)
	if err != nil {
		return nil, err
	}
	if r.issuer == nil || *binding != r.binding {
		return nil, errors.New("fixture root admission mismatch")
	}
	return r.issuer, nil
}

func publish(t *testing.T, f fixture) *executioncap.Capability {
	t.Helper()
	if err := f.owner.Publish(ctx); err != nil {
		t.Fatal(err)
	}
	f.root.compose(t)
	s, err := f.root.reconnect()
	if err != nil || s == nil {
		t.Fatal(err)
	}
	return s
}
func lease(t *testing.T, s *executioncap.Capability) capabilityport.Execution {
	t.Helper()
	l, err := s.Admit(ctx, authority.Read)
	if err != nil || l == nil {
		t.Fatal(err)
	}
	return l
}
func observe(l capabilityport.Execution) error {
	return l.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: l.Binding().ParticipantID,
		Inspect:       func(authority.Snapshot) error { return nil },
	})
}

func TestErrorLostReplyAndInvalidReadbackNeverActivateOrReplay(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*journal)
	}{
		{"lost reply after commit", func(j *journal) { j.publishErr = errors.New("lost ACK") }},
		{"known error", func(j *journal) { j.publishErr = authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "fixture") }},
		{"not original", func(j *journal) {
			j.changeResult = func(v *capabilityport.ConnectorPublication) { v.OriginalPublished = false }
		}},
		{"unknown revision", func(j *journal) { j.changeResult = func(v *capabilityport.ConnectorPublication) { v.Revision = 0 } }},
		{"conflicting identity", func(j *journal) {
			j.changeResult = func(v *capabilityport.ConnectorPublication) { v.Participant.Grant.TaskEpoch++ }
		}},
		{"conflicting scope", func(j *journal) {
			j.changeResult = func(v *capabilityport.ConnectorPublication) { v.Participant.Grant.Workspaces[0].Root = "/" }
		}},
		{"conflicting policy", func(j *journal) {
			j.changeResult = func(v *capabilityport.ConnectorPublication) { v.Approval.Generation++ }
		}},
		{"changed original expiry", func(j *journal) {
			j.changeResult = func(v *capabilityport.ConnectorPublication) {
				v.Participant.Grant.ExpiresAt = v.Participant.Grant.ExpiresAt.Add(time.Second)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			test.change(f.journal)
			refused(t, f.owner.Publish(ctx))
			refused(t, f.owner.Publish(ctx))
			_, err := f.owner.Reconnect(ctx)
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
			j.changeResult = func(v *capabilityport.ConnectorPublication) { v.Revision = 0 }
		}, kernel.Unknown, code, lost},
		{"not original", func(j *journal) {
			j.changeResult = func(v *capabilityport.ConnectorPublication) { v.OriginalPublished = false }
		}, kernel.Unknown, code, nil},
		{"unknown revision", func(j *journal) { j.changeResult = func(v *capabilityport.ConnectorPublication) { v.Revision = 0 } }, kernel.Unknown, code, nil},
		{"conflicting identity", func(j *journal) {
			j.changeResult = func(v *capabilityport.ConnectorPublication) { v.Participant.Grant.TaskEpoch++ }
		}, kernel.Unknown, code, nil},
		{"conflicting policy", func(j *journal) {
			j.changeResult = func(v *capabilityport.ConnectorPublication) { v.Approval.Generation++ }
		}, kernel.Unknown, code, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			test.change(f.journal)
			err := f.owner.Publish(ctx)
			var failure *domain.AuthorityFailure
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
type lostResumeJournal struct {
	*journal
	err error
}

func (j *lostResumeJournal) ResumeConnector(c context.Context, v capabilityport.ConnectorLaunch) (capabilityport.ConnectorPublication, error) {
	if j.err != nil {
		return capabilityport.ConnectorPublication{}, j.err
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
		other, err := connectorcap.New(&sync.Mutex{}, f.journal, f.guard, f.clock, l)
		if err != nil {
			t.Fatal(err)
		}
		_, err = other.Reconnect(ctx)
		refused(t, err)
		refused(t, other.Publish(ctx))
		_, err = other.Reconnect(ctx)
		refused(t, err)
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
		err := f.owner.Withdraw(ctx)
		if failed {
			refused(t, err)
		} else if err != nil {
			t.Fatal(err)
		}
		refused(t, observe(l))
		_, err = f.owner.Reconnect(ctx)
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
	_, err := s.Admit(ctx, authority.Read)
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
			_, err := f.owner.Reconnect(ctx)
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
	original := sealed(t, old)
	f.clock.advance(2 * time.Second) // Original persisted participant has expired.
	f.journal.change(func(j *journal) { j.approval.ExpiresAt = j.approval.ExpiresAt.Add(time.Hour) })
	s2, err := f.root.reconnect()
	if err != nil || s != s2 {
		t.Fatal(err)
	}
	next := lease(t, s2)
	if !next.Deadline().After(deadline) || !old.Deadline().Equal(deadline) || !authority.SameParticipantCeiling(sealed(t, next), original) {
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
	if !reflect.DeepEqual(sealed(t, next).Grant.Workspaces[0].Paths, []string{"README.md"}) {
		t.Fatal("constructor aliased scope")
	}
	f.clock.advance(13 * time.Second)
	refused(t, observe(old))
	f.journal.change(func(j *journal) { j.approval.Workspaces[0].Root = "/" })
	_, err = s.Admit(ctx, authority.Read)
	refused(t, err)
	refused(t, observe(next))
}

type reader struct {
	files.Unasked
	hook  func()
	reads int
}

func (r *reader) Read(context.Context, clientport.ReadParams) (*clientport.ReadResult, error) {
	r.reads++
	if r.hook != nil {
		r.hook()
	}
	return &clientport.ReadResult{
		Text:  "fixture secret",
		Bytes: 14,
	}, nil
}
func (*reader) List(context.Context, clientport.ListParams) (*clientport.ListResult, error) {
	return nil, errors.New("unused fixture")
}
func TestFinalDisclosureUsesOneExistingExecutionLease(t *testing.T) {
	for _, fence := range []bool{false, true} {
		f := newFixture(t)
		l := lease(t, publish(t, f))
		r := &reader{hook: func() {
			if fence {
				f.guard.change(func(g *guard) { g.current = false })
			} else if err := f.owner.Withdraw(ctx); err != nil {
				t.Fatal(err)
			}
		}}
		route := &workspacefixture.Route{
			Files:  r,
			Access: l,
		}
		w := workspacesvc.New(workspacesvc.Deps{
			Clock: f.clock,
			Route: computerfixture.Route(route.Current),
		})
		out, err := w.Read(ctx, workspacesvc.ReadQuery{
			WorkspaceID:  "work",
			RelativePath: "README.md",
		})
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
		finished <- l.WithSnapshot(ctx, repoport.WithSnapshotParams{
			ParticipantID: l.Binding().ParticipantID,
			Inspect:       func(authority.Snapshot) error { close(entered); <-release; return nil },
		})
	}()
	<-entered
	started, done := make(chan struct{}), make(chan error, 1)
	go func() { close(started); done <- f.owner.Withdraw(ctx) }()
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
	for _, makeOwner := range []func() (*connectorcap.Capability, error){
		func() (*connectorcap.Capability, error) {
			return connectorcap.New(nil, f.journal, f.guard, f.clock, f.launch)
		},
		func() (*connectorcap.Capability, error) {
			return connectorcap.New(&sync.Mutex{}, nil, f.guard, f.clock, f.launch)
		},
		func() (*connectorcap.Capability, error) {
			return connectorcap.New(&sync.Mutex{}, f.journal, nil, f.clock, f.launch)
		},
		func() (*connectorcap.Capability, error) {
			return connectorcap.New(&sync.Mutex{}, f.journal, f.guard, nil, f.launch)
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
	refused(t, f.owner.Publish(cancelled))
	refused(t, f.owner.Publish(ctx))
	if f.journal.publishes.Load() != 0 {
		t.Fatal("cancelled dispatch")
	}
}

type guardFunc func(context.Context, connector.Host, func(bool) error) error

func (f guardFunc) WithConnectorCurrent(c context.Context, params capabilityport.WithConnectorCurrentParams) error {
	h := params.Host
	cb := params.Inspect

	return f(c, h, cb)
}

func TestBrokenGuardCallbacksFailClosedWithoutDuplicateInspection(t *testing.T) {
	for _, kind := range []string{"silent", "double", "swallowed", "error after callback"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			var broken atomic.Bool
			g := guardFunc(func(_ context.Context, _ connector.Host, cb func(bool) error) error {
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
			s, err := connectorcap.New(&sync.Mutex{}, f.journal, g, f.clock, f.launch)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Publish(ctx); err != nil {
				t.Fatal(err)
			}
			broken.Store(true)
			calls := 0
			refused(t, s.WithCurrent(ctx, func(*authority.Binding) error { calls++; return nil }))
			if calls > 1 {
				t.Fatal("consumer inspected twice")
			}
			broken.Store(false)
			_, err = s.Reconnect(ctx)
			refused(t, err)
		})
	}
}

func TestGuardFenceDuringPublicationCannotActivate(t *testing.T) {
	f := newFixture(t)
	f.journal.publishHook = func() { f.guard.change(func(g *guard) { g.current = false }) }
	refused(t, f.owner.Publish(ctx))
	f.guard.change(func(g *guard) { g.current = true })
	_, err := f.owner.Reconnect(ctx)
	refused(t, err)
	refused(t, f.owner.Publish(ctx))
	if f.journal.publishes.Load() != 1 {
		t.Fatal("stale host replayed")
	}

	f = newFixture(t)
	f.guard.change(func(g *guard) { g.current = false })
	refused(t, f.owner.Publish(ctx))
	if f.journal.publishes.Load() != 0 {
		t.Fatal("stale host published")
	}
}

func TestConsumerRefusalDoesNotWithdrawCurrentOwner(t *testing.T) {
	f := newFixture(t)
	s := publish(t, f)
	_, err := s.Admit(ctx, authority.NetworkUse)
	refused(t, err)
	if err := observe(lease(t, s)); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("consumer result")
	if err := f.owner.WithCurrent(ctx, func(*authority.Binding) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatal("consumer error lost", err)
	}
	if _, err := f.owner.Reconnect(ctx); err != nil {
		t.Fatal("consumer refusal withdrew owner", err)
	}
}

type observedGate struct {
	mutex sync.Mutex
	held  atomic.Bool
}

func (g *observedGate) Lock() {
	g.mutex.Lock()
	g.held.Store(true)
}
func (g *observedGate) Unlock() {
	g.held.Store(false)
	g.mutex.Unlock()
}

func TestInjectedGateProtectsInspectionAndReleasesBeforeJournalCalls(t *testing.T) {
	f := newFixture(t)
	gate := &observedGate{}
	owner, err := connectorcap.New(gate, f.journal, f.guard, f.clock, f.launch)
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
	if err := owner.Publish(ctx); err != nil {
		t.Fatal(err)
	}
	calls := 0
	if err := owner.WithCurrent(ctx, func(b *authority.Binding) error {
		calls++
		if b == nil || !gate.held.Load() {
			t.Fatal("inspection outside injected gate")
		}
		return nil
	}); err != nil || calls != 1 {
		t.Fatal("inspection count", calls, err)
	}
	if err := owner.Withdraw(ctx); err != nil {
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
// A failed original Stop withdrawal is the owner's only one: neither a second
// Stop nor the ordinary withdrawal reaches the journal after it.
// A withdrawal that fences the owner while the journal call runs cannot turn an
// acknowledged write into a refusal, even when a refusal comes with it.
func TestFencedPublicationWithAcknowledgedWriteIsUnknownDespiteRefusal(t *testing.T) {
	f := newFixture(t)
	refusal := authority.Fail("COMPUTER_APPROVAL_NOT_FOUND", "fixture")
	f.journal.publishErr = refusal
	entered, release := make(chan struct{}), make(chan struct{})
	f.journal.publishHook = func() { close(entered); <-release }
	done := make(chan error, 1)
	go func() { done <- f.owner.Publish(ctx) }()
	<-entered
	refused(t, f.owner.Withdraw(ctx))
	close(release)
	err := <-done
	var first *domain.AuthorityFailure
	if kernel.Of(err) != kernel.Unknown || !errors.Is(err, refusal) || !errors.As(err, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" {
		t.Fatal("fenced acknowledged write became a refusal", err)
	}
}

func TestCancellationWhileTheGuardWaitsRevokesNothing(t *testing.T) {
	f := newFixture(t)
	if err := f.owner.Publish(ctx); err != nil {
		t.Fatal(err)
	}
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	f.guard.check = cancel
	inspected := false
	err := f.owner.WithCurrent(c, func(*authority.Binding) error { inspected = true; return nil })
	var failure *domain.AuthorityFailure
	if !errors.As(err, &failure) || failure.Code != "WORKSPACE_REQUEST_CANCELLED" || failure.Source != "native-workspace" || inspected {
		t.Fatal("cancelled request", inspected, err)
	}
	f.guard.check = nil
	if binding, err := f.owner.Reconnect(ctx); err != nil || binding == nil {
		t.Fatal("a cancelled request revoked the live owner", err)
	}
	// Lost host authority stays terminal, whoever asks.
	f.guard.change(func(g *guard) { g.current = false })
	refused(t, f.owner.WithCurrent(ctx, func(*authority.Binding) error { return nil }))
	f.guard.change(func(g *guard) { g.current = true })
	refused(t, f.owner.WithCurrent(ctx, func(*authority.Binding) error { return nil }))
}

// A cancellation never hides a host lost in the same check.
func TestCancellationDoesNotHideALostHost(t *testing.T) {
	f := newFixture(t)
	if err := f.owner.Publish(ctx); err != nil {
		t.Fatal(err)
	}
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	f.guard.check = func() { cancel(); f.guard.current = false }
	refused(t, f.owner.WithCurrent(c, func(*authority.Binding) error { t.Fatal("inspected"); return nil }))
	f.guard.check = nil
	f.guard.change(func(g *guard) { g.current = true })
	if binding, err := f.owner.Reconnect(ctx); err == nil || binding != nil {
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
	refused(t, f.owner.Publish(c))
	f.guard.check = nil
	if f.journal.publishes.Load() != 0 {
		t.Fatal("cancelled dispatch")
	}
	refused(t, f.owner.Publish(ctx))
}

// The callback is the disclosure: it runs exactly once while both the owner
// gate and the host guard are held, pending and active alike.
func TestWithCurrentInspectsOnceUnderTheOwnerAndHostGates(t *testing.T) {
	f := newFixture(t)
	gate := &sync.Mutex{}
	s, err := connectorcap.New(gate, f.journal, f.guard, f.clock, f.launch)
	if err != nil {
		t.Fatal(err)
	}
	inspect := func(wantBound bool) {
		t.Helper()
		calls := 0
		if err := s.WithCurrent(ctx, func(b *authority.Binding) error {
			calls++
			if gate.TryLock() || f.guard.gate.TryLock() {
				t.Fatal("inspected outside a gate")
			}
			if (b != nil) != wantBound {
				t.Fatal("binding presence", b)
			}
			return nil
		}); err != nil || calls != 1 {
			t.Fatal(err, calls)
		}
		if !gate.TryLock() {
			t.Fatal("owner gate kept")
		}
		gate.Unlock()
	}
	inspect(false)
	if err := s.Publish(ctx); err != nil {
		t.Fatal(err)
	}
	inspect(true)
}

// An absent callback or owner is refused before anything is judged, and the
// refusal revokes nothing.
func TestWithCurrentRefusesAnAbsentCallbackOrOwner(t *testing.T) {
	f := newFixture(t)
	publish(t, f)
	refused(t, f.owner.WithCurrent(ctx, nil))
	var missing *connectorcap.Capability
	refused(t, missing.WithCurrent(ctx, func(*authority.Binding) error { t.Fatal("inspected"); return nil }))
	if _, err := f.owner.Reconnect(ctx); err != nil {
		t.Fatal("a refused call withdrew the owner", err)
	}
}

// The owner answers a refusal as the port does: an error and never a value,
// over a missing Capability as over a pending one.
func TestBorrowedOwnerDisclosesNothingOnRefusal(t *testing.T) {
	f := newFixture(t)
	for name, service := range map[string]*connectorcap.Capability{
		"missing": nil,
		"pending": f.owner,
	} {
		t.Run(name, func(t *testing.T) {
			b := service
			ceiling, err := b.ExecutionCeiling(ctx)
			refused(t, err)
			binding, err := b.Reconnect(ctx)
			refused(t, err)
			if ceiling != nil || binding != nil {
				t.Fatal("refusal disclosed", ceiling, binding)
			}
			refused(t, b.Release(ctx))
			refused(t, b.WithCurrent(ctx, nil))
		})
	}
	var absent *connectorcap.Capability
	refused(t, absent.WithCurrent(ctx, func(*authority.Binding) error { t.Fatal("inspected"); return nil }))
	refused(t, absent.Publish(ctx))
	refused(t, absent.Resume(ctx))
	refused(t, absent.Withdraw(ctx))
	refused(t, absent.WithdrawOriginalStop(ctx, "parent"))
	refused(t, absent.ConfirmOwnerStop(ctx))
}

// The Capability itself never answers a result beside an error.
func TestRefusedOwnerOperationsAnswerNoResult(t *testing.T) {
	f := newFixture(t)
	refusals := map[string]func() (bool, error){
		"release": func() (bool, error) {
			return true, f.owner.Release(ctx)
		},
		"ceiling": func() (bool, error) {
			out, err := f.owner.ExecutionCeiling(ctx)
			return out == nil, err
		},
		"confirm stop": func() (bool, error) {
			return true, f.owner.ConfirmOwnerStop(ctx)
		},
	}
	for name, call := range refusals {
		t.Run(name, func(t *testing.T) {
			empty, err := call()
			refused(t, err)
			if !empty {
				t.Fatal("result beside refusal")
			}
		})
	}
}

type slotOwner struct {
	owner *connectorcap.Capability
}

func ownerSession() connectorcap.Session[*slotOwner] {
	return connectorcap.Session[*slotOwner]{
		Owner:       func(p *slotOwner) *connectorcap.Capability { return p.owner },
		Unavailable: func() error { return errors.New("unavailable") },
	}
}
