package connector_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/tests/support/files"
)

// Pure owner policy fixtures only. No native suites, filesystem, host, transport,
// provider, startup or external Setup proof is exercised. Root owns digest creation
// and the assertion that the real List and final disclosure have succeeded.
type verificationGate struct{ held bool }

func (g *verificationGate) Lock() {
	if g.held {
		panic("fixture owner gate reentered")
	}
	g.held = true
}
func (g *verificationGate) Unlock() {
	if !g.held {
		panic("fixture owner gate not held")
	}
	g.held = false
}

type verificationJournal struct {
	*journal
	snapshots int
	gate      *verificationGate
}

func (j *verificationJournal) WithSnapshot(c context.Context, id string, inspect func(port.AccessSnapshot) error) error {
	if j.gate.held {
		panic("fixture journal entered under owner gate")
	}
	j.snapshots++
	return j.journal.WithSnapshot(c, id, inspect)
}

type verificationFixture struct {
	fixture
	gate *verificationGate
	io   *verificationJournal
}

func newVerificationFixture(t *testing.T) verificationFixture {
	t.Helper()
	f := newFixture(t)
	f.launch.VerificationChallenge = [32]byte{1, 9}
	other := f.launch.Approval.Workspaces[0]
	other.WorkspaceID, other.Root = "other", "/other"
	f.launch.Approval.Workspaces = append(f.launch.Approval.Workspaces, other)
	approvedOnly := other
	approvedOnly.WorkspaceID, approvedOnly.Root = "approved-only", "/approved-only"
	f.launch.Approval.Workspaces = append(f.launch.Approval.Workspaces, approvedOnly)
	scope := f.launch.Admission.Workspaces[0]
	scope.WorkspaceID, scope.Root = other.WorkspaceID, other.Root
	f.launch.Admission.Workspaces = append(f.launch.Admission.Workspaces, scope)
	f.journal.approval = f.launch.Approval.Clone()
	g := &verificationGate{}
	j := &verificationJournal{journal: f.journal, gate: g}
	var err error
	f.owner, err = connector.New(g, j, f.guard, f.clock, f.launch)
	if err != nil {
		t.Fatal(err)
	}
	f.root.owner, f.root.journal = f.owner, j
	f.guard.check = func() {
		if !g.held {
			t.Fatal("verification guard entered outside owner gate")
		}
	}
	return verificationFixture{fixture: f, gate: g, io: j}
}

func (f verificationFixture) observation() connectordomain.ConnectorVerification {
	return connectordomain.ConnectorVerification{Host: f.launch.Host,
		Binding:         authority.Binding{Identity: f.launch.Admission.Identity, ParticipantID: f.launch.Participant.ParticipantID, TurnID: f.launch.TurnCorrelation},
		ChallengeDigest: f.launch.VerificationChallenge, WorkspaceID: "work", CallID: "go-list-call", EntryCount: 2}
}

func verificationActive(t *testing.T) verificationFixture {
	t.Helper()
	f := newVerificationFixture(t)
	if err := connector.Borrow(f.owner).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	return f
}

func verificationBegin(t *testing.T, f verificationFixture) {
	t.Helper()
	v := f.observation()
	if err := connector.Borrow(f.owner).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, v.CallID); err != nil {
		t.Fatal(err)
	}
}

func verificationAbsent(t *testing.T, s *connector.Service) {
	t.Helper()
	v, err := connector.Borrow(s).CurrentVerification(ctx)
	if err != nil || v != nil {
		t.Fatalf("want absent verification, got %+v, %v", v, err)
	}
}

func verificationRefused(t *testing.T, s *connector.Service, c context.Context) {
	t.Helper()
	v, err := connector.Borrow(s).CurrentVerification(c)
	if v != nil {
		t.Fatal("refused verification disclosed", v)
	}
	refused(t, err)
}

type verificationLister struct {
	files.Unasked
	calls int
	err   error
}

func (*verificationLister) Read(context.Context, store.ReadRequest) (*store.ReadResponse, error) {
	return nil, errors.New("unused pure fixture")
}
func (l *verificationLister) List(context.Context, store.ListRequest) (*store.ListResponse, error) {
	l.calls++
	if l.err != nil {
		return nil, l.err
	}
	return &store.ListResponse{Entries: []string{"fixture-a", "fixture-b"}, Truncated: true}, nil
}

func TestConnectorVerificationExactProof(t *testing.T) {
	f := verificationActive(t)
	verificationAbsent(t, f.owner)
	if err := connector.Borrow(f.owner).CheckVerificationChallenge(ctx, f.launch.VerificationChallenge); err != nil {
		t.Fatal(err)
	}
	verificationBegin(t, f)
	f.root.compose(t)
	l, err := admitLease(ctx, f.root.issuer, authority.List)
	if err != nil {
		t.Fatal(err)
	}
	b := l.Binding()
	list := &verificationLister{}
	w := workspace.New(l, list, f.clock)
	result, err := w.List(ctx, workspace.ListQuery{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch,
		ParticipantID: b.ParticipantID, TurnID: b.TurnID, WorkspaceID: "work", RelativePath: "README.md", CallID: "go-list-call"})
	if err != nil || result == nil || list.calls != 1 {
		t.Fatal("pure Go List did not finish", result, err)
	}
	observed := f.observation()
	observed.EntryCount, observed.Truncated = uint32(len(result.Entries)), result.Truncated
	snapshots := f.io.snapshots
	if err := connector.Borrow(f.owner).RecordVerification(ctx, f.launch.VerificationChallenge, observed); err != nil {
		t.Fatal(err)
	}
	v, err := connector.Borrow(f.owner).CurrentVerification(ctx)
	if err != nil || v == nil || *v != observed {
		t.Fatal("exact Go identity changed", v, err)
	}
	if f.io.snapshots != snapshots+2 || f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 0 || list.calls != 1 || f.gate.held {
		t.Fatal("verification skipped current journal, replayed List or leaked the owner gate")
	}
}

func TestConnectorVerificationCrossedFields(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*connectordomain.ConnectorVerification)
	}{
		{"profile", func(v *connectordomain.ConnectorVerification) { v.Host.ProfileID += "-other" }},
		{"backend", func(v *connectordomain.ConnectorVerification) { v.Host.BackendGeneration += "-other" }},
		{"build", func(v *connectordomain.ConnectorVerification) { v.Host.BuildID += "-other" }},
		{"runtime", func(v *connectordomain.ConnectorVerification) { v.Host.RuntimeID += "-other" }},
		{"launch digest", func(v *connectordomain.ConnectorVerification) { v.Host.LaunchDigest += "-other" }},
		{"connector generation", func(v *connectordomain.ConnectorVerification) { v.Host.ConnectorGeneration++ }},
		{"owner", func(v *connectordomain.ConnectorVerification) { v.Binding.OwnerID += "-other" }},
		{"session", func(v *connectordomain.ConnectorVerification) { v.Binding.SessionID += "-other" }},
		{"task", func(v *connectordomain.ConnectorVerification) { v.Binding.TaskID += "-other" }},
		{"epoch", func(v *connectordomain.ConnectorVerification) { v.Binding.TaskEpoch++ }},
		{"participant", func(v *connectordomain.ConnectorVerification) { v.Binding.ParticipantID += "-other" }},
		{"turn", func(v *connectordomain.ConnectorVerification) { v.Binding.TurnID += "-other" }},
		{"digest", func(v *connectordomain.ConnectorVerification) { v.ChallengeDigest[0]++ }},
		{"zero digest", func(v *connectordomain.ConnectorVerification) { v.ChallengeDigest = [32]byte{} }},
		{"workspace", func(v *connectordomain.ConnectorVerification) { v.WorkspaceID = "unknown" }},
		{"approval without admission", func(v *connectordomain.ConnectorVerification) { v.WorkspaceID = "approved-only" }},
		{"empty workspace", func(v *connectordomain.ConnectorVerification) { v.WorkspaceID = "" }},
		{"empty call", func(v *connectordomain.ConnectorVerification) { v.CallID = "" }},
		{"count", func(v *connectordomain.ConnectorVerification) { v.EntryCount = 501 }},
		{"maximum count", func(v *connectordomain.ConnectorVerification) { v.EntryCount = ^uint32(0) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := verificationActive(t)
			verificationBegin(t, f)
			v := f.observation()
			test.edit(&v)
			refused(t, connector.Borrow(f.owner).RecordVerification(ctx, f.launch.VerificationChallenge, v))
			verificationRefused(t, f.owner, ctx)
			if f.io.snapshots == 0 || f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 0 {
				t.Fatal("invalid observation skipped current journal or changed publication")
			}
			if err := connector.Borrow(f.owner).RecordVerification(ctx, f.launch.VerificationChallenge, f.observation()); err != nil {
				t.Fatal("consumer refusal revoked current owner", err)
			}
		})
	}
	for _, digest := range [][32]byte{{}, {2, 9}} {
		f := verificationActive(t)
		verificationBegin(t, f)
		refused(t, connector.Borrow(f.owner).RecordVerification(ctx, digest, f.observation()))
		verificationRefused(t, f.owner, ctx)
	}
	// Matching supplied/observed values cannot replace the constructor challenge.
	f := verificationActive(t)
	verificationBegin(t, f)
	v := f.observation()
	v.ChallengeDigest[0]++
	refused(t, connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v))
	verificationRefused(t, f.owner, ctx)
}

func TestConnectorVerificationCountBoundaries(t *testing.T) {
	for _, count := range []uint32{0, 500} {
		for _, truncated := range []bool{false, true} {
			f := verificationActive(t)
			verificationBegin(t, f)
			v := f.observation()
			v.EntryCount, v.Truncated = count, truncated
			if err := connector.Borrow(f.owner).RecordVerification(ctx, f.launch.VerificationChallenge, v); err != nil {
				t.Fatal(err)
			}
			out, err := connector.Borrow(f.owner).CurrentVerification(ctx)
			if err != nil || out == nil || *out != v {
				t.Fatal(out, err)
			}
		}
	}
}

func TestConnectorVerificationImmutableCopyAndDuplicate(t *testing.T) {
	f := verificationActive(t)
	verificationBegin(t, f)
	original := f.observation()
	v := original
	if err := connector.Borrow(f.owner).RecordVerification(ctx, f.launch.VerificationChallenge, v); err != nil {
		t.Fatal(err)
	}
	v.Host.RuntimeID = "changed-input"
	f.launch.VerificationChallenge[0]++
	f.launch.Admission.Workspaces[0].WorkspaceID = "changed-constructor"
	f.launch.Approval.Workspaces[0].WorkspaceID = "changed-constructor"
	out, err := connector.Borrow(f.owner).CurrentVerification(ctx)
	if err != nil || out == nil || *out != original {
		t.Fatal("constructor/input aliased", out, err)
	}
	out.Binding.TurnID, out.CallID = "changed-output", "changed-output"
	out.ChallengeDigest[0]++
	out.EntryCount++
	out.Truncated = !out.Truncated
	for i := 0; i < 2; i++ {
		refused(t, connector.Borrow(f.owner).BeginVerification(ctx, original.ChallengeDigest, original.WorkspaceID, original.CallID))
		if err := connector.Borrow(f.owner).RecordVerification(ctx, original.ChallengeDigest, original); err != nil {
			t.Fatal("exact duplicate refused", err)
		}
		copy, err := connector.Borrow(f.owner).CurrentVerification(ctx)
		if err != nil || copy == nil || *copy != original || copy == out {
			t.Fatal("retained value aliased/replaced", copy, err)
		}
	}
	for _, edit := range []func(*connectordomain.ConnectorVerification){
		func(v *connectordomain.ConnectorVerification) { v.CallID = "competing-call" },
		func(v *connectordomain.ConnectorVerification) { v.EntryCount++ },
		func(v *connectordomain.ConnectorVerification) { v.Truncated = !v.Truncated },
		func(v *connectordomain.ConnectorVerification) { v.WorkspaceID = "other" },
	} {
		other := original
		edit(&other)
		refused(t, connector.Borrow(f.owner).RecordVerification(ctx, original.ChallengeDigest, other))
	}
	out, err = connector.Borrow(f.owner).CurrentVerification(ctx)
	if err != nil || out == nil || *out != original || f.io.snapshots == 0 || f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 0 {
		t.Fatal("duplicate/conflict changed proof or skipped current journal", out, err)
	}
}

func TestConnectorVerificationNilAndCancellation(t *testing.T) {
	var missing *connector.Service
	refused(t, connector.Borrow(missing).CheckVerificationChallenge(ctx, [32]byte{1}))
	refused(t, connector.Borrow(missing).BeginVerification(ctx, [32]byte{1}, "work", "call"))
	refused(t, connector.Borrow(missing).RecordVerification(ctx, [32]byte{1}, connectordomain.ConnectorVerification{}))
	verificationRefused(t, missing, ctx)
	for _, kind := range []string{"nil", "cancelled", "during guard"} {
		t.Run(kind, func(t *testing.T) {
			f := verificationActive(t)
			c, cancel := context.WithCancel(ctx)
			defer cancel()
			switch kind {
			case "nil":
				c = nil
			case "cancelled":
				cancel()
			default:
				f.guard.check = cancel
			}
			refused(t, connector.Borrow(f.owner).BeginVerification(c, f.launch.VerificationChallenge, "work", "go-list-call"))
			refused(t, connector.Borrow(f.owner).RecordVerification(c, f.launch.VerificationChallenge, f.observation()))
			refused(t, connector.Borrow(f.owner).CheckVerificationChallenge(c, f.launch.VerificationChallenge))
			verificationRefused(t, f.owner, c)
			f.guard.check = nil
			verificationAbsent(t, f.owner)
			verificationBegin(t, f)
			refused(t, connector.Borrow(f.owner).RecordVerification(c, f.launch.VerificationChallenge, f.observation()))
			verificationRefused(t, f.owner, ctx)
			refused(t, connector.Borrow(f.owner).BeginVerification(ctx, f.launch.VerificationChallenge, "work", "go-list-call"))
			if err := connector.Borrow(f.owner).RecordVerification(ctx, f.launch.VerificationChallenge, f.observation()); err != nil {
				t.Fatal("cancelled observation revoked live owner", err)
			}
			verificationRefused(t, f.owner, c)
		})
	}
}

func TestConnectorVerificationLateWithdrawnUnavailableAndExpired(t *testing.T) {
	for _, retained := range []bool{false, true} {
		for _, kind := range []string{"withdrawn", "host lost", "guard unavailable", "approval expired"} {
			t.Run(kind+"/"+map[bool]string{false: "unobserved", true: "retained"}[retained], func(t *testing.T) {
				f := verificationActive(t)
				verificationBegin(t, f)
				v := f.observation()
				if retained {
					if err := connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v); err != nil {
						t.Fatal(err)
					}
				}
				switch kind {
				case "withdrawn":
					if err := connector.Borrow(f.owner).Withdraw(ctx); err != nil {
						t.Fatal(err)
					}
				case "host lost":
					f.guard.current = false
				case "guard unavailable":
					f.guard.err = errors.New("fixture unavailable")
				case "approval expired":
					f.clock.advance(time.Hour)
				}
				refused(t, connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v))
				refused(t, connector.Borrow(f.owner).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, v.CallID))
				refused(t, connector.Borrow(f.owner).CheckVerificationChallenge(ctx, v.ChallengeDigest))
				verificationRefused(t, f.owner, ctx)
				if kind == "host lost" || kind == "guard unavailable" {
					f.guard.current, f.guard.err = true, nil
					verificationRefused(t, f.owner, ctx)
					refused(t, connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v))
				}
			})
		}
	}
}

func TestConnectorVerificationPendingUnsupportedAndReconstructedOwner(t *testing.T) {
	f := newVerificationFixture(t)
	verificationAbsent(t, f.owner)
	refused(t, connector.Borrow(f.owner).BeginVerification(ctx, f.launch.VerificationChallenge, "work", "go-list-call"))
	refused(t, connector.Borrow(f.owner).CheckVerificationChallenge(ctx, f.launch.VerificationChallenge))
	refused(t, connector.Borrow(f.owner).RecordVerification(ctx, f.launch.VerificationChallenge, f.observation()))
	if err := connector.Borrow(f.owner).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	verificationBegin(t, f)
	if err := connector.Borrow(f.owner).RecordVerification(ctx, f.launch.VerificationChallenge, f.observation()); err != nil {
		t.Fatal(err)
	}
	other, err := connector.New(&verificationGate{}, f.io, f.guard, f.clock, f.launch)
	if err != nil {
		t.Fatal(err)
	}
	f.guard.check = nil
	verificationAbsent(t, other)
	refused(t, connector.Borrow(other).BeginVerification(ctx, f.launch.VerificationChallenge, "work", "go-list-call"))
	refused(t, connector.Borrow(other).CheckVerificationChallenge(ctx, f.launch.VerificationChallenge))
	refused(t, connector.Borrow(other).RecordVerification(ctx, f.launch.VerificationChallenge, f.observation()))
	refused(t, connector.Borrow(other).Publish(ctx))
	verificationRefused(t, other, ctx)

	legacy := newFixture(t)
	if err := connector.Borrow(legacy.owner).Publish(ctx); err != nil {
		t.Fatal("zero-challenge legacy publication changed", err)
	}
	verificationAbsent(t, legacy.owner)
	refused(t, connector.Borrow(legacy.owner).BeginVerification(ctx, [32]byte{}, "work", "go-list-call"))
	refused(t, connector.Borrow(legacy.owner).CheckVerificationChallenge(ctx, [32]byte{}))
	refused(t, connector.Borrow(legacy.owner).RecordVerification(ctx, [32]byte{}, connectordomain.ConnectorVerification{}))
	if _, err := connector.Borrow(legacy.owner).Reconnect(ctx); err != nil {
		t.Fatal("zero-challenge legacy reconnect changed", err)
	}
}

func TestConnectorVerificationChallengePreflight(t *testing.T) {
	f := verificationActive(t)
	list := &verificationLister{}
	for _, digest := range [][32]byte{{}, {2, 9}} {
		// Root's pure preflight fixture never reaches List with a wrong digest.
		if err := connector.Borrow(f.owner).CheckVerificationChallenge(ctx, digest); err == nil {
			_, _ = list.List(ctx, store.ListRequest{})
			t.Fatal("wrong challenge admitted List")
		} else {
			refused(t, err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := connector.Borrow(f.owner).CheckVerificationChallenge(ctx, f.launch.VerificationChallenge); err != nil {
			t.Fatal("exact challenge refused", err)
		}
		verificationAbsent(t, f.owner)
	}
	if list.calls != 0 || f.io.snapshots != 6 || f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 0 || f.gate.held {
		t.Fatal("preflight recorded proof, missed journal checks or leaked gate")
	}
	verificationBegin(t, f)
	if err := connector.Borrow(f.owner).RecordVerification(ctx, f.launch.VerificationChallenge, f.observation()); err != nil {
		t.Fatal(err)
	}
	if err := connector.Borrow(f.owner).CheckVerificationChallenge(ctx, f.launch.VerificationChallenge); err != nil {
		t.Fatal("retained observation changed preflight", err)
	}
}

func TestConnectorVerificationPublishingAndLateCompletion(t *testing.T) {
	f := newVerificationFixture(t)
	v := f.observation()
	f.journal.publishHook = func() {
		verificationAbsent(t, f.owner)
		refused(t, connector.Borrow(f.owner).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, v.CallID))
		refused(t, connector.Borrow(f.owner).CheckVerificationChallenge(ctx, v.ChallengeDigest))
		refused(t, connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v))
		// Pure synchronous fixture: withdrawal precedes the late publication result.
		refused(t, connector.Borrow(f.owner).Withdraw(ctx))
	}
	refused(t, connector.Borrow(f.owner).Publish(ctx))
	if f.journal.p == nil {
		t.Fatal("fixture did not complete a late publication")
	}
	verificationRefused(t, f.owner, ctx)
	refused(t, connector.Borrow(f.owner).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, v.CallID))
	refused(t, connector.Borrow(f.owner).CheckVerificationChallenge(ctx, v.ChallengeDigest))
	refused(t, connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v))
	if f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 1 || f.io.snapshots == 0 {
		t.Fatal("late completion replayed effects or skipped current journal")
	}
}

func TestConnectorVerificationBrokenGuard(t *testing.T) {
	for _, operation := range []string{"check", "begin", "record", "current"} {
		for _, kind := range []string{"silent", "double", "swallowed", "error after callback"} {
			t.Run(operation+"/"+kind, func(t *testing.T) {
				f := newVerificationFixture(t)
				broken := false
				g := guardFunc(func(_ context.Context, _ connectordomain.Host, cb func(bool) error) error {
					if !f.gate.held {
						t.Fatal("guard entered without owner gate")
					}
					if !broken {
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
						return errors.New("fixture guard failed after callback")
					}
				})
				s, err := connector.New(f.gate, f.io, g, f.clock, f.launch)
				if err != nil {
					t.Fatal(err)
				}
				if err := connector.Borrow(s).Publish(ctx); err != nil {
					t.Fatal(err)
				}
				v := f.observation()
				if operation == "record" || operation == "current" {
					if err := connector.Borrow(s).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, v.CallID); err != nil {
						t.Fatal(err)
					}
				}
				if operation == "current" {
					if err := connector.Borrow(s).RecordVerification(ctx, v.ChallengeDigest, v); err != nil {
						t.Fatal(err)
					}
				}
				broken = true
				switch operation {
				case "check":
					refused(t, connector.Borrow(s).CheckVerificationChallenge(ctx, v.ChallengeDigest))
				case "begin":
					refused(t, connector.Borrow(s).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, v.CallID))
				case "record":
					refused(t, connector.Borrow(s).RecordVerification(ctx, v.ChallengeDigest, v))
				default:
					verificationRefused(t, s, ctx)
				}
				broken = false
				verificationRefused(t, s, ctx)
				refused(t, connector.Borrow(s).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, v.CallID))
				refused(t, connector.Borrow(s).CheckVerificationChallenge(ctx, v.ChallengeDigest))
				refused(t, connector.Borrow(s).RecordVerification(ctx, v.ChallengeDigest, v))
				if f.io.snapshots == 0 || f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 0 || f.gate.held {
					t.Fatal("broken guard disclosed proof, replayed effects or leaked gate")
				}
			})
		}
	}
}

func TestConnectorVerificationBeginRejectsWithoutConsuming(t *testing.T) {
	for _, test := range []struct {
		name      string
		digest    [32]byte
		workspace string
		call      string
	}{
		{"zero challenge", [32]byte{}, "work", "call"},
		{"wrong challenge", [32]byte{2, 9}, "work", "call"},
		{"empty workspace", [32]byte{1, 9}, "", "call"},
		{"unknown workspace", [32]byte{1, 9}, "unknown", "call"},
		{"unadmitted workspace", [32]byte{1, 9}, "approved-only", "call"},
		{"empty call", [32]byte{1, 9}, "work", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := verificationActive(t)
			refused(t, connector.Borrow(f.owner).BeginVerification(ctx, test.digest, test.workspace, test.call))
			verificationAbsent(t, f.owner)
			verificationBegin(t, f)
			verificationRefused(t, f.owner, ctx)
			if f.io.snapshots == 0 || f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 0 || f.gate.held {
				t.Fatal("Begin skipped current journal or leaked the owner gate")
			}
		})
	}
}

func TestConnectorVerificationAttemptCannotReplay(t *testing.T) {
	for _, kind := range []string{"pending", "known failure", "lost outcome"} {
		t.Run(kind, func(t *testing.T) {
			f := verificationActive(t)
			v := f.observation()
			verificationBegin(t, f)
			verificationRefused(t, f.owner, ctx)
			list := &verificationLister{}
			if kind != "pending" {
				if kind == "known failure" {
					list.err = authority.Fail("WORKSPACE_HELPER_FAILED", "pure-fixture")
				} else {
					list.err = errors.New("pure fixture lost List outcome")
				}
				f.root.compose(t)
				l, err := admitLease(ctx, f.root.issuer, authority.List)
				if err != nil {
					t.Fatal(err)
				}
				b := l.Binding()
				w := workspace.New(l, list, f.clock)
				out, err := w.List(ctx, workspace.ListQuery{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch,
					ParticipantID: b.ParticipantID, TurnID: b.TurnID, WorkspaceID: v.WorkspaceID, RelativePath: "README.md", CallID: v.CallID})
				if out != nil || err == nil || list.calls != 1 {
					t.Fatal("fixture did not produce the first failed List", out, err, list.calls)
				}
			}
			out, err := connector.Borrow(f.owner).CurrentVerification(ctx)
			var unavailable *authority.Failure
			if out != nil || !errors.As(err, &unavailable) || unavailable.Code != "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED" || unavailable.Retry != "never" {
				t.Fatal("unfinished attempt was not classified unavailable without retry", out, err)
			}
			verificationRenew(f, 72*time.Hour) // Known renewal cannot clear any failed or unknown attempt.
			calls, snapshots := list.calls, f.io.snapshots
			for _, next := range []struct{ workspace, call string }{{v.WorkspaceID, v.CallID}, {"other", v.CallID}, {v.WorkspaceID, "next-call"}} {
				verificationRefused(t, f.owner, ctx)
				// A successful challenge check observes identity; it cannot reopen Begin.
				if err := connector.Borrow(f.owner).CheckVerificationChallenge(ctx, v.ChallengeDigest); err != nil {
					t.Fatal(err)
				}
				refused(t, connector.Borrow(f.owner).BeginVerification(ctx, v.ChallengeDigest, next.workspace, next.call))
			}
			verificationRefused(t, f.owner, ctx)
			if list.calls != calls || f.io.snapshots != snapshots+10 || f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 0 || f.gate.held {
				t.Fatal("pending/failed attempt replayed List or missed current journal checks")
			}
		})
	}
}

func TestConnectorVerificationRecordRequiresMatchingBegin(t *testing.T) {
	f := verificationActive(t)
	v := f.observation()
	refused(t, connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v))
	verificationAbsent(t, f.owner)
	verificationBegin(t, f)
	for _, edit := range []func(*connectordomain.ConnectorVerification){
		func(out *connectordomain.ConnectorVerification) { out.WorkspaceID = "other" },
		func(out *connectordomain.ConnectorVerification) { out.CallID = "another-call" },
	} {
		other := v
		edit(&other)
		refused(t, connector.Borrow(f.owner).RecordVerification(ctx, other.ChallengeDigest, other))
		verificationRefused(t, f.owner, ctx)
		refused(t, connector.Borrow(f.owner).BeginVerification(ctx, other.ChallengeDigest, other.WorkspaceID, other.CallID))
	}
	// Only the original attempt's successful evidence may complete it. Observing
	// it rechecks current authority and cannot authorize another Begin.
	for i := 0; i < 2; i++ {
		if err := connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v); err != nil {
			t.Fatal(err)
		}
		out, err := connector.Borrow(f.owner).CurrentVerification(ctx)
		if err != nil || out == nil || *out != v {
			t.Fatal("matching completed proof changed", out, err)
		}
		refused(t, connector.Borrow(f.owner).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, v.CallID))
	}
	if f.io.snapshots == 0 || f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 0 || f.gate.held {
		t.Fatal("Record or duplicate Begin skipped current journal or replayed effects")
	}
}

func catalogueVerificationActive(t *testing.T) verificationFixture {
	t.Helper()
	f := newVerificationFixture(t)
	f.launch.Approval.Workspaces, f.launch.Approval.Capabilities = nil, nil
	f.launch.Approval.Commands = authority.NoCommands
	f.launch.Admission.Workspaces, f.launch.Admission.Capabilities = nil, nil
	f.launch.Admission.Commands = authority.NoCommands
	f.launch.Participant.MutationOwnership = authority.NoOwnership
	f.journal.approval = f.launch.Approval.Clone()
	var err error
	f.owner, err = connector.New(f.gate, f.io, f.guard, f.clock, f.launch)
	if err != nil {
		t.Fatal(err)
	}
	f.root.owner = f.owner
	if err := connector.Borrow(f.owner).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	return f
}

func catalogueObservation(f verificationFixture) connectordomain.ConnectorVerification {
	v := f.observation()
	v.Catalogue, v.WorkspaceID, v.EntryCount = true, "", 0
	return v
}

func TestEmptyCatalogueVerificationHasDistinctProofAndOneAttempt(t *testing.T) {
	f := catalogueVerificationActive(t)
	v := catalogueObservation(f)
	verificationAbsent(t, f.owner)
	if err := connector.Borrow(f.owner).BeginVerification(ctx, v.ChallengeDigest, "invented", v.CallID); err == nil {
		t.Fatal("empty grant admitted workspace verification")
	}
	if err := connector.Borrow(f.owner).BeginCatalogueVerification(ctx, v.ChallengeDigest, v.CallID); err != nil {
		t.Fatal(err)
	}
	verificationRefused(t, f.owner, ctx) // Reserved is not proof of completion.
	if err := connector.Borrow(f.owner).BeginCatalogueVerification(ctx, v.ChallengeDigest, "another-call"); err == nil {
		t.Fatal("pending catalogue replayed")
	}
	if err := connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v); err != nil {
		t.Fatal(err)
	}
	got, err := connector.Borrow(f.owner).CurrentVerification(ctx)
	if err != nil || got == nil || *got != v {
		t.Fatalf("catalogue proof: %+v %v", got, err)
	}
	if err := connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v); err != nil {
		t.Fatal(err)
	}
	if err := connector.Borrow(f.owner).BeginVerification(ctx, v.ChallengeDigest, "invented", "later"); err == nil {
		t.Fatal("completed catalogue enabled List")
	}
	f.clock.advance(time.Hour)
	verificationRefused(t, f.owner, ctx)
}

func TestCatalogueVerificationRejectsCrossedAndNonemptyProof(t *testing.T) {
	for name, change := range map[string]func(*connectordomain.ConnectorVerification){
		"workspace proof": func(v *connectordomain.ConnectorVerification) { v.Catalogue = false },
		"workspace id":    func(v *connectordomain.ConnectorVerification) { v.WorkspaceID = "work" },
		"count":           func(v *connectordomain.ConnectorVerification) { v.EntryCount = 1 },
		"truncated":       func(v *connectordomain.ConnectorVerification) { v.Truncated = true },
		"call":            func(v *connectordomain.ConnectorVerification) { v.CallID = "other" },
		"challenge":       func(v *connectordomain.ConnectorVerification) { v.ChallengeDigest[0]++ },
		"host":            func(v *connectordomain.ConnectorVerification) { v.Host.RuntimeID = "other" },
		"binding":         func(v *connectordomain.ConnectorVerification) { v.Binding.TurnID = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			f := catalogueVerificationActive(t)
			v := catalogueObservation(f)
			if err := connector.Borrow(f.owner).BeginCatalogueVerification(ctx, v.ChallengeDigest, v.CallID); err != nil {
				t.Fatal(err)
			}
			change(&v)
			if err := connector.Borrow(f.owner).RecordVerification(ctx, f.launch.VerificationChallenge, v); err == nil {
				t.Fatal("invalid catalogue proof recorded")
			}
			verificationRefused(t, f.owner, ctx)
		})
	}
	f := verificationActive(t)
	v := f.observation()
	if err := connector.Borrow(f.owner).BeginCatalogueVerification(ctx, v.ChallengeDigest, v.CallID); err == nil {
		t.Fatal("nonempty grant bypassed workspace verification")
	}
	verificationBegin(t, f)
	if err := connector.Borrow(f.owner).BeginCatalogueVerification(ctx, v.ChallengeDigest, "fallback"); err == nil {
		t.Fatal("uncertain workspace attempt fell back to catalogue")
	}
}

func TestCatalogueVerificationRevocationWinsRecordingAndObservation(t *testing.T) {
	for _, complete := range []bool{false, true} {
		f := catalogueVerificationActive(t)
		v := catalogueObservation(f)
		if err := connector.Borrow(f.owner).BeginCatalogueVerification(ctx, v.ChallengeDigest, v.CallID); err != nil {
			t.Fatal(err)
		}
		if complete {
			if err := connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v); err != nil {
				t.Fatal(err)
			}
		}
		f.journal.change(func(j *journal) { j.revoked = true })
		if err := connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v); err == nil {
			t.Fatal("revoked catalogue proof recorded")
		}
		verificationRefused(t, f.owner, ctx)
	}
}

// These use the same pure owner/journal fixtures as verification_test.go. A time
// advance and a known time-only journal update model the root join; they do not
// qualify trusted settings, Store IO, timers, wake hooks or a native connector.
func verificationRenew(f verificationFixture, elapsed time.Duration) {
	f.clock.advance(elapsed)
	f.journal.change(func(j *journal) { j.approval.ExpiresAt = f.clock.Now().Add(authority.TaskGrantLifetime) })
}

func TestConnectorVerificationUsesCurrentApprovalBeyondOriginalLaunch(t *testing.T) {
	for _, elapsed := range []time.Duration{time.Second, time.Hour, 12 * time.Hour, 24 * time.Hour, 72 * time.Hour} {
		for _, retained := range []bool{false, true} {
			t.Run(elapsed.String()+"/"+map[bool]string{false: "new", true: "retained"}[retained], func(t *testing.T) {
				f := verificationActive(t)
				v := f.observation()
				if retained {
					verificationBegin(t, f)
					if err := connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v); err != nil {
						t.Fatal(err)
					}
				}
				ceiling, err := connector.Borrow(f.owner).ExecutionCeiling(ctx)
				if err != nil {
					t.Fatal(err)
				}
				verificationRenew(f, elapsed)
				if err := connector.Borrow(f.owner).CheckVerificationChallenge(ctx, v.ChallengeDigest); err != nil {
					t.Fatal("current same-policy approval refused", err)
				}
				if !retained {
					verificationAbsent(t, f.owner)
					verificationBegin(t, f)
					if err := connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v); err != nil {
						t.Fatal(err)
					}
				}
				for i := 0; i < 2; i++ {
					out, err := connector.Borrow(f.owner).CurrentVerification(ctx)
					if err != nil || out == nil || *out != v {
						t.Fatal("original proof changed", out, err)
					}
					refused(t, connector.Borrow(f.owner).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, "new-call"))
					if err := connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v); err != nil {
						t.Fatal("original duplicate refused", err)
					}
				}
				after, err := connector.Borrow(f.owner).ExecutionCeiling(ctx)
				if err != nil || !reflect.DeepEqual(after, ceiling) {
					t.Fatal("immutable launch ceiling changed", after, err)
				}
				if f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 0 {
					t.Fatal("renewal republished owner")
				}
			})
		}
	}
}

func TestConnectorVerificationCannotUseExpiredOrChangedCurrentAuthority(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*journal, time.Time)
	}{
		{"revoked", func(j *journal, _ time.Time) { j.revoked = true }},
		{"participant absent", func(j *journal, _ time.Time) { j.p = nil }},
		{"owner", func(j *journal, _ time.Time) { j.approval.OwnerID += "-other" }},
		{"computer", func(j *journal, _ time.Time) { j.approval.ComputerID += "-other" }},
		{"generation", func(j *journal, _ time.Time) { j.approval.Generation++ }},
		{"root", func(j *journal, _ time.Time) { j.approval.Workspaces[0].Root = "/elsewhere" }},
		{"physical root", func(j *journal, _ time.Time) { j.approval.Workspaces[0].RootIdentity.Inode = "9" }},
		{"root device", func(j *journal, _ time.Time) { j.approval.Workspaces[0].RootIdentity.Device = "9" }},
		{"git metadata", func(j *journal, _ time.Time) {
			j.approval.Workspaces[0].GitMetadata = &authority.GitMetadata{GitDirectory: "/work/.git", CommonDirectory: "/work/.git"}
		}},
		{"git history", func(j *journal, _ time.Time) { j.approval.Workspaces[0].GitHistoryApproved = true }},
		{"shell verified", func(j *journal, _ time.Time) { j.approval.Workspaces[0].ShellVerified = true }},
		{"write mode", func(j *journal, _ time.Time) { j.approval.Workspaces[0].Access = authority.ReadAccess }},
		{"capability", func(j *journal, _ time.Time) { j.approval.Capabilities = j.approval.Capabilities[:1] }},
		{"exclusion", func(j *journal, _ time.Time) {
			j.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/README.md"}}
		}},
		{"network", func(j *journal, _ time.Time) { j.approval.Network = authority.ApprovedNetwork }},
		{"commands", func(j *journal, _ time.Time) { j.approval.Commands = authority.NoCommands }},
		{"file policy", func(j *journal, _ time.Time) { j.approval.FilePolicy = authority.RootScopedFiles }},
		{"participant identity", func(j *journal, _ time.Time) { j.p.Grant.TaskEpoch++ }},
		{"participant scope", func(j *journal, _ time.Time) { j.p.Grant.Workspaces[0].Paths = []string{"elsewhere"} }},
		{"participant capability", func(j *journal, _ time.Time) { j.p.Grant.Capabilities = j.p.Grant.Capabilities[:1] }},
		{"participant role", func(j *journal, _ time.Time) { j.p.Role = authority.Agent }},
		{"participant ownership", func(j *journal, _ time.Time) { j.p.MutationOwnership = authority.NoOwnership }},
		{"participant parent", func(j *journal, _ time.Time) { j.p.ParentParticipantID = "different-parent" }},
		{"current exact expiry", func(j *journal, now time.Time) { j.approval.ExpiresAt = now }},
		{"current past expiry", func(j *journal, now time.Time) { j.approval.ExpiresAt = now.Add(-time.Millisecond) }},
		{"current expiry invalid", func(j *journal, _ time.Time) { j.approval.ExpiresAt = time.UnixMilli(9007199254740992) }},
		{"current expiry fractional", func(j *journal, now time.Time) { j.approval.ExpiresAt = now.Add(time.Hour + time.Nanosecond) }},
	} {
		for _, retained := range []bool{false, true} {
			t.Run(test.name+"/"+map[bool]string{false: "new", true: "retained"}[retained], func(t *testing.T) {
				f := verificationActive(t)
				v := f.observation()
				if retained {
					verificationBegin(t, f)
					if err := connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v); err != nil {
						t.Fatal(err)
					}
				}
				// Keep launch time still valid: only the independent current journal
				// can detect this refusal, not a launch-clock check or cached policy.
				f.journal.change(func(j *journal) { test.edit(j, f.clock.Now()) })
				refused(t, connector.Borrow(f.owner).CheckVerificationChallenge(ctx, v.ChallengeDigest))
				refused(t, connector.Borrow(f.owner).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, v.CallID))
				refused(t, connector.Borrow(f.owner).RecordVerification(ctx, v.ChallengeDigest, v))
				verificationRefused(t, f.owner, ctx)
				if f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 0 {
					t.Fatal("refusal replayed publication")
				}
			})
		}
	}
}

func TestConnectorVerificationUnknownSurvivesRenewal(t *testing.T) {
	f := verificationActive(t)
	v := f.observation()
	verificationBegin(t, f) // Reserved; outcome remains unknown forever.
	for _, elapsed := range []time.Duration{time.Second, 12 * time.Hour, 24 * time.Hour, 72 * time.Hour} {
		verificationRenew(f, elapsed)
		verificationRefused(t, f.owner, ctx)
		if err := connector.Borrow(f.owner).CheckVerificationChallenge(ctx, v.ChallengeDigest); err != nil {
			t.Fatal(err)
		}
		for _, next := range []struct{ workspace, call string }{{v.WorkspaceID, v.CallID}, {"other", v.CallID}, {v.WorkspaceID, "new-call"}} {
			refused(t, connector.Borrow(f.owner).BeginVerification(ctx, v.ChallengeDigest, next.workspace, next.call))
		}
	}
	if f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 0 {
		t.Fatal("unknown replayed")
	}
}

func TestConnectorVerificationRenewalKeepsOriginalExecutionDeadline(t *testing.T) {
	for _, kind := range []authority.Capability{authority.List, authority.Verify} {
		t.Run(string(kind), func(t *testing.T) {
			f := verificationActive(t)
			// Verify is a root-selected composite capability in this pure fixture.
			if kind == authority.Verify {
				f = newVerificationFixture(t)
				f.launch.Approval.Capabilities = append(f.launch.Approval.Capabilities, authority.Verify)
				f.launch.Admission.Capabilities = append(f.launch.Admission.Capabilities, authority.Verify)
				f.journal.approval = f.launch.Approval.Clone()
				var err error
				f.owner, err = connector.New(f.gate, f.io, f.guard, f.clock, f.launch)
				if err != nil {
					t.Fatal(err)
				}
				f.root.owner = f.owner
				if err = connector.Borrow(f.owner).Publish(ctx); err != nil {
					t.Fatal(err)
				}
			}
			verificationBegin(t, f)
			f.root.compose(t)
			l, err := admitLease(ctx, f.root.issuer, kind)
			if err != nil {
				t.Fatal(err)
			}
			deadline, participant := l.Deadline(), l.Participant()
			budget := authority.OrdinaryExecutionLifetime
			if kind == authority.Verify {
				budget = authority.VerificationExecutionLifetime
			}
			if !deadline.Equal(f.clock.Now().Add(budget)) {
				t.Fatal("wrong fixed execution budget", deadline, budget)
			}
			verificationRenew(f, deadline.Sub(f.clock.Now())-time.Millisecond)
			if err := observe(l); err != nil {
				t.Fatal("lease cut short", err)
			}
			f.clock.advance(time.Millisecond)
			if err := connector.Borrow(f.owner).CheckVerificationChallenge(ctx, f.launch.VerificationChallenge); err != nil {
				t.Fatal("new observation refused", err)
			}
			refused(t, observe(l)) // Root must use this exact final disclosure lease.
			if !l.Deadline().Equal(deadline) || !reflect.DeepEqual(l.Participant(), participant) {
				t.Fatal("old lease extended")
			}
			verificationRefused(t, f.owner, ctx)
			refused(t, connector.Borrow(f.owner).BeginVerification(ctx, f.launch.VerificationChallenge, "work", "new-call"))
			next, err := admitLease(ctx, f.root.issuer, kind)
			if err != nil || !next.Deadline().After(deadline) {
				t.Fatal("new operation did not use current approval", err)
			}
		})
	}
}

// A deliberately broken journal tests callback enforcement without Store IO.
// Production journal remains the existing Store adapter.
type verificationJournalFunc struct {
	repo.ConnectorJournal
	read func(context.Context, string, func(port.AccessSnapshot) error) error
}

func (j verificationJournalFunc) WithSnapshot(c context.Context, id string, cb func(port.AccessSnapshot) error) error {
	return j.read(c, id, cb)
}

func TestConnectorVerificationCurrentJournalFailures(t *testing.T) {
	for _, kind := range []string{"silent", "double", "swallowed", "error after callback", "unclassified error", "approval absent"} {
		t.Run(kind, func(t *testing.T) {
			f := newVerificationFixture(t)
			j := verificationJournalFunc{ConnectorJournal: f.io, read: func(c context.Context, id string, cb func(port.AccessSnapshot) error) error {
				switch kind {
				case "silent":
					return nil
				case "double":
					return f.io.WithSnapshot(c, id, func(v port.AccessSnapshot) error { _ = cb(v); _ = cb(v); return nil })
				case "swallowed":
					_ = cb(port.AccessSnapshot{})
					return nil
				case "error after callback":
					_ = f.io.WithSnapshot(c, id, cb)
					return errors.New("fixture lost read outcome")
				case "unclassified error":
					return errors.New("fixture unavailable")
				default:
					return f.io.WithSnapshot(c, id, func(v port.AccessSnapshot) error { v.Approval = nil; return cb(v) })
				}
			}}
			owner, err := connector.New(f.gate, j, f.guard, f.clock, f.launch)
			if err != nil {
				t.Fatal(err)
			}
			if err = connector.Borrow(owner).Publish(ctx); err != nil {
				t.Fatal(err)
			}
			refused(t, connector.Borrow(owner).CheckVerificationChallenge(ctx, f.launch.VerificationChallenge))
			refused(t, connector.Borrow(owner).BeginVerification(ctx, f.launch.VerificationChallenge, "work", "call"))
			verificationRefused(t, owner, ctx)
			refused(t, connector.Borrow(owner).RecordVerification(ctx, f.launch.VerificationChallenge, f.observation()))
		})
	}
}

func TestConnectorVerificationConcurrentBeginRemainsOneShot(t *testing.T) {
	f := newFixture(t)
	f.launch.VerificationChallenge = [32]byte{1, 9}
	var err error
	f.owner, err = connector.New(&sync.Mutex{}, f.journal, f.guard, f.clock, f.launch)
	if err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(f.owner).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	f.clock.advance(72 * time.Hour)
	f.journal.change(func(j *journal) { j.approval.ExpiresAt = f.clock.Now().Add(authority.TaskGrantLifetime) })
	f.guard.change(func(g *guard) {
		g.check = func() {
			if !f.journal.inSnapshot.Load() {
				t.Error("verification guard entered before access snapshot")
			}
		}
	})
	start := make(chan struct{})
	var wg sync.WaitGroup
	var reserved atomic.Int64
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if connector.Borrow(f.owner).BeginVerification(ctx, f.launch.VerificationChallenge, "work", "call") == nil {
				reserved.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if reserved.Load() != 1 {
		t.Fatal("attempt reservation duplicated", reserved.Load())
	}
	verificationRefused(t, f.owner, ctx)
}

func TestConnectorVerificationFenceWinsAfterJournalEntry(t *testing.T) {
	for _, kind := range []string{"host revoked", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			f := newVerificationFixture(t)
			c, cancel := context.WithCancel(ctx)
			defer cancel()
			fence := false
			j := verificationJournalFunc{ConnectorJournal: f.io, read: func(c context.Context, id string, cb func(port.AccessSnapshot) error) error {
				return f.io.WithSnapshot(c, id, func(v port.AccessSnapshot) error {
					if fence {
						if kind == "host revoked" {
							f.guard.change(func(g *guard) { g.current = false })
						} else {
							cancel()
						}
					}
					return cb(v)
				})
			}}
			owner, err := connector.New(f.gate, j, f.guard, f.clock, f.launch)
			if err != nil {
				t.Fatal(err)
			}
			if err = connector.Borrow(owner).Publish(ctx); err != nil {
				t.Fatal(err)
			}
			v := f.observation()
			if err = connector.Borrow(owner).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, v.CallID); err != nil {
				t.Fatal(err)
			}
			if err = connector.Borrow(owner).RecordVerification(ctx, v.ChallengeDigest, v); err != nil {
				t.Fatal(err)
			}
			fence = true
			verificationRefused(t, owner, c)
			if kind == "host revoked" {
				f.guard.change(func(g *guard) { g.current = true })
				fence = false
				verificationRefused(t, owner, ctx) // Same owner never recovers positive liveness.
			}
		})
	}
}

func TestConnectorVerificationUnknownSnapshotOutcomeKeepsAttempt(t *testing.T) {
	f := newVerificationFixture(t)
	lost := false
	j := verificationJournalFunc{ConnectorJournal: f.io, read: func(c context.Context, id string, cb func(port.AccessSnapshot) error) error {
		err := f.io.WithSnapshot(c, id, cb)
		if lost {
			return errors.New("fixture unknown read outcome after reservation")
		}
		return err
	}}
	owner, err := connector.New(f.gate, j, f.guard, f.clock, f.launch)
	if err != nil {
		t.Fatal(err)
	}
	if err = connector.Borrow(owner).Publish(ctx); err != nil {
		t.Fatal(err)
	}
	v := f.observation()
	lost = true
	refused(t, connector.Borrow(owner).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, v.CallID))
	lost = false // Only the observation channel recovers, never the attempt.
	verificationRenew(f, 72*time.Hour)
	if err = connector.Borrow(owner).CheckVerificationChallenge(ctx, v.ChallengeDigest); err != nil {
		t.Fatal(err)
	}
	verificationRefused(t, owner, ctx)
	refused(t, connector.Borrow(owner).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, v.CallID))
	refused(t, connector.Borrow(owner).BeginVerification(ctx, v.ChallengeDigest, v.WorkspaceID, "new-call"))
	if f.journal.publishes.Load() != 1 || f.journal.withdrawals.Load() != 0 {
		t.Fatal("unknown outcome replayed authority effect")
	}
}

func TestConnectorVerificationInvalidCurrentClockDoesNotConsumeAttempt(t *testing.T) {
	for _, millis := range []int64{-1, 0, 9007199254740992} {
		f := verificationActive(t)
		original := f.clock.Now().UnixMilli()
		f.clock.ms.Store(millis)
		refused(t, connector.Borrow(f.owner).CheckVerificationChallenge(ctx, f.launch.VerificationChallenge))
		refused(t, connector.Borrow(f.owner).BeginVerification(ctx, f.launch.VerificationChallenge, "work", "call"))
		verificationRefused(t, f.owner, ctx)
		f.clock.ms.Store(original)
		verificationAbsent(t, f.owner)
		verificationBegin(t, f)
		verificationRefused(t, f.owner, ctx)
	}
}
