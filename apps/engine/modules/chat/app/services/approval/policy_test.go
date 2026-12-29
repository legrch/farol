package approval

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// All identities and clocks are synthetic; these tests attest pure policy only.
var testScope = account.Scope{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session"}

type testClock struct {
	now  uint64
	hook func()
}

// The helpers keep each operation's values positional for the cases and refuse
// a result that accompanies an error or is missing without one.
func approveOn(s *Service, ctx context.Context, id string, revision uint64, seen domainapproval.AccountObservation) (*Grant, error) {
	out, err := s.Approve(ctx, ApproveCommand{ApprovalID: id, ExpectedRevision: revision, Observation: seen})
	if (err == nil) == (out == nil) {
		panic("result and error")
	}
	if err != nil {
		return nil, err
	}
	return out.Grant, nil
}

func revokeOn(s *Service, ctx context.Context, revision uint64) (uint64, error) {
	out, err := s.Revoke(ctx, RevokeCommand{ExpectedRevision: revision})
	if (err == nil) == (out == nil) {
		panic("result and error")
	}
	if err != nil {
		return 0, err
	}
	return out.Revision, nil
}

func revisionOf(s *Service, ctx context.Context) (uint64, error) {
	out, err := s.Revision(ctx, RevisionQuery{})
	if (err == nil) == (out == nil) {
		panic("result and error")
	}
	if err != nil {
		return 0, err
	}
	return out.Revision, nil
}

func (c *testClock) NowMillis() uint64 {
	if c.hook != nil {
		c.hook()
	}
	return c.now
}

type testGate struct {
	sync.Mutex
	inside bool
}

func (g *testGate) Lock() { g.Mutex.Lock(); g.inside = true }

func (g *testGate) Unlock() { g.inside = false; g.Mutex.Unlock() }

func observation() domainapproval.AccountObservation {
	return domainapproval.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("a", 64), ObservedAtMillis: 10000, ExpiresAtMillis: 20000}
}

func fixture(t *testing.T) (*Service, *testGate, *testClock) {
	t.Helper()
	gate, clock := &testGate{}, &testClock{now: 10000}
	s, err := New(testScope, gate, clock)
	if err != nil {
		t.Fatal(err)
	}
	return s, gate, clock
}

func approve(t *testing.T, s *Service, id string, revision uint64) *Grant {
	t.Helper()
	g, err := approveOn(s, context.Background(), id, revision, observation())
	if err != nil || g == nil {
		t.Fatalf("approve: grant=%v error=%v", g != nil, err)
	}
	return g
}

func revision(t *testing.T, s *Service, want uint64) {
	t.Helper()
	got, err := revisionOf(s, context.Background())
	if err != nil || got != want {
		t.Fatalf("revision=%d error=%v want=%d", got, err, want)
	}
}

func refused(t *testing.T, g *Grant, ctx context.Context, scope account.Scope, id string, o domainapproval.AccountObservation, want error) {
	t.Helper()
	called := false
	err := g.WithCurrent(ctx, scope, id, o, func(account.Approval) error { called = true; return nil })
	if err != want || called {
		t.Fatalf("refusal error=%v want=%v callback=%v", err, want, called)
	}
}

func accepted(t *testing.T, g *Grant, id string) account.Approval {
	t.Helper()
	var value account.Approval
	count := 0
	err := g.WithCurrent(context.Background(), testScope, id, observation(), func(v account.Approval) error {
		count++
		value = v
		return nil
	})
	if err != nil || count != 1 {
		t.Fatalf("current error=%v callbacks=%d", err, count)
	}
	return value
}

func TestNewScopeAndDependencies(t *testing.T) {
	for _, bad := range []string{"", strings.Repeat("x", 121), "has space", "tab\t", "delete\x7f", "control\u0085", string([]byte{0xff})} {
		for field := 0; field < 4; field++ {
			scope := testScope
			fields := []*string{&scope.ProfileID, &scope.BackendGeneration, &scope.OwnerID, &scope.SessionID}
			*fields[field] = bad
			if s, err := New(scope, &testGate{}, &testClock{}); s != nil || err != domainapproval.Invalid {
				t.Fatalf("field=%d invalid scope admitted", field)
			}
		}
	}
	scope := testScope
	scope.OwnerID = strings.Repeat("é", 60) // 120 bytes, valid UTF-8.
	if _, err := New(scope, &testGate{}, &testClock{}); err != nil {
		t.Fatal(err)
	}
	if _, err := New(testScope, nil, &testClock{}); err != domainapproval.Invalid {
		t.Fatal(err)
	}
	if _, err := New(testScope, &testGate{}, nil); err != domainapproval.Invalid {
		t.Fatal(err)
	}
	s, _, _ := fixture(t)
	revision(t, s, 0)
	if got, err := revokeOn(s, context.Background(), 0); got != 0 || err != nil {
		t.Fatal(got, err)
	}
	if _, err := revokeOn(s, context.Background(), 1); err != domainapproval.Mismatch {
		t.Fatal(err)
	}
}

func TestFreshPrincipalEqualityAndNoImplicitRevocation(t *testing.T) {
	s, _, _ := fixture(t)
	g := approve(t, s, "selected", 0)
	for _, label := range []string{"provider-user-changed", "provider-account-changed"} {
		t.Run(label, func(t *testing.T) {
			o := observation()
			o.PrincipalKey = strings.Repeat("b", 64) // Hashing belongs to the observer.
			refused(t, g, context.Background(), testScope, "selected", o, domainapproval.Mismatch)
		})
	}
	o := observation()
	o.State = "unknown" // Populated old fields confer no authority.
	refused(t, g, context.Background(), testScope, "selected", o, domainapproval.Unavailable)
	accepted(t, g, "selected")
	revision(t, s, 1)
}

func TestClockChangesDuringCallbackRefuseSuccess(t *testing.T) {
	for _, tc := range []struct {
		name   string
		now    uint64
		expiry uint64
	}{
		{"expiry", 10001, 10001},
		{"max-age", 15001, 20000},
		{"rollback", 9999, 20000},
		{"unsafe-clock", maxSafeMillis + 1, 20000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, clock := fixture(t)
			g := approve(t, s, "selected", 0)
			o := observation()
			o.ExpiresAtMillis = tc.expiry
			calls := 0
			err := g.WithCurrent(context.Background(), testScope, "selected", o, func(account.Approval) error {
				calls++
				clock.now = tc.now
				return nil
			})
			if err != domainapproval.Stale || calls != 1 {
				t.Fatal(err, calls)
			}
			revision(t, s, 1)
		})
	}
}

func TestCancellationAndCallbackFailure(t *testing.T) {
	s, _, clock := fixture(t)
	g := approve(t, s, "selected", 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	refused(t, g, ctx, testScope, "selected", observation(), domainapproval.Cancelled)
	refused(t, g, nil, testScope, "selected", observation(), domainapproval.Invalid)
	if got, err := approveOn(s, ctx, "cancelled", 1, observation()); got != nil || err != domainapproval.Cancelled {
		t.Fatal(err)
	}
	if _, err := revokeOn(s, ctx, 1); err != domainapproval.Cancelled {
		t.Fatal(err)
	}
	if _, err := revisionOf(s, ctx); err != domainapproval.Cancelled {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	err := g.WithCurrent(ctx, testScope, "selected", observation(), func(account.Approval) error { cancel(); return nil })
	if err != domainapproval.Cancelled {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	clock.hook = cancel // Cancellation during injected sampling, before callback.
	refused(t, g, ctx, testScope, "selected", observation(), domainapproval.Cancelled)
	clock.hook = nil
	ctx, cancel = context.WithCancel(context.Background())
	err = g.WithCurrent(ctx, testScope, "selected", observation(), func(account.Approval) error {
		clock.hook = cancel // Cancellation during the final time recheck.
		return nil
	})
	clock.hook = nil
	if err != domainapproval.Cancelled {
		t.Fatal(err)
	}
	err = g.WithCurrent(context.Background(), testScope, "selected", observation(), func(account.Approval) error { return errors.New("synthetic private callback content") })
	if err != domainapproval.Unavailable || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	revision(t, s, 1)
	accepted(t, g, "selected")
}

func TestFailedCallbackStillRechecksTime(t *testing.T) {
	s, _, clock := fixture(t)
	g := approve(t, s, "selected", 0)
	err := g.WithCurrent(context.Background(), testScope, "selected", observation(), func(account.Approval) error {
		clock.now = 20000
		return errors.New("synthetic callback failure")
	})
	if err != domainapproval.Stale {
		t.Fatal(err)
	}
}

func TestPostCallbackCurrentAndRevisionRecheck(t *testing.T) {
	// Test-only adversarial state corruption isolates both defensive comparisons;
	// public callers cannot write these fields or legally reenter under the Gate.
	for _, mutate := range []func(*Service){func(s *Service) { s.current = nil }, func(s *Service) { s.revision++ }} {
		s, _, _ := fixture(t)
		g := approve(t, s, "selected", 0)
		err := g.WithCurrent(context.Background(), testScope, "selected", observation(), func(account.Approval) error { mutate(s); return nil })
		if err != domainapproval.Stale {
			t.Fatal(err)
		}
	}
}
