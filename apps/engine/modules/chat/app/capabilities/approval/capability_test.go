package approval

import (
	"context"
	"strings"
	"sync"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// All identities and clocks are synthetic; these tests attest pure policy only.
var testScope = account.Scope{
	ProfileID:         "profile",
	BackendGeneration: "backend",
	OwnerID:           "owner",
	SessionID:         "session",
}

type testClock struct {
	now  uint64
	hook func()
}

// The helpers keep each operation's values positional for the cases and refuse
// a result that accompanies an error or is missing without one.
func approveOn(s *Capability, ctx context.Context, id string, revision uint64, seen approval.AccountObservation) (*grant, error) {
	out, err := s.Approve(ctx, capabilityport.ApproveParams{
		ApprovalID:       id,
		ExpectedRevision: revision,
		Observation:      seen,
	})
	if (err == nil) == (out == nil) {
		panic("result and error")
	}
	if err != nil {
		return nil, err
	}
	return out.(*grant), nil
}

func revokeOn(s *Capability, ctx context.Context, revision uint64) (uint64, error) {
	out, err := s.Revoke(ctx, revision)
	if err != nil && out != 0 {
		panic("result and error")
	}
	return out, err
}

// revisionOf observes, under the owner's gate, the revision the next command
// must name.
func revisionOf(s *Capability) uint64 {
	s.gate.Lock()
	defer s.gate.Unlock()
	return s.revision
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

func observation() approval.AccountObservation {
	return approval.AccountObservation{
		State:            "observed",
		Source:           "provider-session-v1",
		PrincipalKey:     strings.Repeat("a", 64),
		ObservedAtMillis: 10000,
		ExpiresAtMillis:  20000,
	}
}

func fixture(t *testing.T) (*Capability, *testGate, *testClock) {
	t.Helper()
	gate, clock := &testGate{}, &testClock{now: 10000}
	s, err := New(testScope, gate, clock)
	if err != nil {
		t.Fatal(err)
	}
	return s, gate, clock
}

func approve(t *testing.T, s *Capability, id string, revision uint64) *grant {
	t.Helper()
	g, err := approveOn(s, context.Background(), id, revision, observation())
	if err != nil || g == nil {
		t.Fatalf("approve: grant=%v error=%v", g != nil, err)
	}
	return g
}

func revision(t *testing.T, s *Capability, want uint64) {
	t.Helper()
	if got := revisionOf(s); got != want {
		t.Fatalf("revision=%d want=%d", got, want)
	}
}

func refused(t *testing.T, g *grant, ctx context.Context, scope account.Scope, id string, o approval.AccountObservation, want error) {
	t.Helper()
	called := false
	err := g.WithCurrent(ctx, capabilityport.WithCurrentParams{
		Scope:       scope,
		ApprovalID:  id,
		Observation: o,
	}, func(account.Approval) error { called = true; return nil })
	if err != want || called {
		t.Fatalf("refusal error=%v want=%v callback=%v", err, want, called)
	}
}

func accepted(t *testing.T, g *grant, id string) account.Approval {
	t.Helper()
	var value account.Approval
	count := 0
	err := g.WithCurrent(context.Background(), capabilityport.WithCurrentParams{
		Scope:       testScope,
		ApprovalID:  id,
		Observation: observation(),
	}, func(v account.Approval) error {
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
			if s, err := New(scope, &testGate{}, &testClock{}); s != nil || err != domain.ErrApprovalInvalid {
				t.Fatalf("field=%d invalid scope admitted", field)
			}
		}
	}
	scope := testScope
	scope.OwnerID = strings.Repeat("é", 60) // 120 bytes, valid UTF-8.
	if _, err := New(scope, &testGate{}, &testClock{}); err != nil {
		t.Fatal(err)
	}
	if _, err := New(testScope, nil, &testClock{}); err != domain.ErrApprovalInvalid {
		t.Fatal(err)
	}
	if _, err := New(testScope, &testGate{}, nil); err != domain.ErrApprovalInvalid {
		t.Fatal(err)
	}
	s, _, _ := fixture(t)
	revision(t, s, 0)
	if got, err := revokeOn(s, context.Background(), 0); got != 0 || err != nil {
		t.Fatal(got, err)
	}
	if _, err := revokeOn(s, context.Background(), 1); err != domain.ErrApprovalMismatch {
		t.Fatal(err)
	}
}

func TestClockBoundsAgeBoundaryAndRollback(t *testing.T) {
	for _, now := range []uint64{0, maxSafeMillis + 1, ^uint64(0)} {
		s, _, clock := fixture(t)
		clock.now = now
		if g, err := approveOn(s, context.Background(), "first", 0, observation()); g != nil || err != domain.ErrApprovalStale {
			t.Fatal(g != nil, err)
		}
		revision(t, s, 0)
	}
	s, _, clock := fixture(t)
	g := approve(t, s, "selected", 0)
	clock.now = 15000 // Exactly max age is accepted.
	accepted(t, g, "selected")
	clock.now = 15001
	refused(t, g, context.Background(), testScope, "selected", observation(), domain.ErrApprovalStale)
	clock.now = 15000 // Earlier failed check established a clock watermark.
	refused(t, g, context.Background(), testScope, "selected", observation(), domain.ErrApprovalStale)
	revision(t, s, 1)
	// Subtraction near the largest safe integer never overflows.
	s2, _, clock2 := fixture(t)
	clock2.now = maxSafeMillis - 1
	o := observation()
	o.ObservedAtMillis, o.ExpiresAtMillis = maxSafeMillis-5001, maxSafeMillis
	near, err := approveOn(s2, context.Background(), "near-limit", 0, o)
	if near == nil || err != nil {
		t.Fatal(err)
	}
	clock2.now = maxSafeMillis
	refused(t, near, context.Background(), testScope, "near-limit", o, domain.ErrApprovalStale)
}

func TestZeroServicesAreRefused(t *testing.T) {
	for _, s := range []*Capability{nil, {}} {
		if g, err := approveOn(s, context.Background(), "id", 0, observation()); g != nil || err != domain.ErrApprovalInvalid {
			t.Fatal(err)
		}
		if _, err := revokeOn(s, context.Background(), 0); err != domain.ErrApprovalInvalid {
			t.Fatal(err)
		}
		if err := s.ready(context.Background()); err != domain.ErrApprovalInvalid {
			t.Fatal(err)
		}
	}
}
