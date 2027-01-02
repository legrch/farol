package history

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// testGate is the dedicated per-owner serialization the composition injects.
type testGate struct {
	sync.Mutex
}

// profileRoot is a profile root that answers as a test says.
type profileRoot func() error

func (r profileRoot) Qualify() error {
	return r()
}

func TestCapabilityPinsCurrentOwnerWithoutExecutionAuthority(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scope := capabilityport.HistoryReadScope{
		ProfileID:         "profile",
		BackendGeneration: "current",
		OwnerID:           "owner",
	}
	qualified := true
	a, err := New(ctx, scope, new(testGate), profileRoot(func() error {
		if !qualified {
			return errors.New("root changed")
		}
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	l, err := a.AdmitHistoryRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	inspect := func(actual capabilityport.HistoryReadScope) error {
		calls++
		if actual != scope {
			t.Fatal("reader identity crossed")
		}
		return nil
	}
	if err := l.WithCurrent(ctx, inspect); err != nil || calls != 1 {
		t.Fatal(err)
	}
	qualified = false
	if err := l.WithCurrent(ctx, inspect); err == nil || calls != 1 {
		t.Fatal("root change authorized read")
	}
	qualified = true
	a.Close()
	a.Close()
	if err := l.WithCurrent(ctx, inspect); err == nil || calls != 1 {
		t.Fatal("closed lifetime revived lease")
	}
	if l, err := a.AdmitHistoryRead(ctx); err == nil || l != nil {
		t.Fatal("closed lifetime admitted new read")
	}
	// A new owner object never changes the original lease's captured lifetime.
	next, err := New(ctx, capabilityport.HistoryReadScope{
		ProfileID:         "profile",
		BackendGeneration: "next",
		OwnerID:           "other",
	}, new(testGate), profileRoot(func() error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if err := l.WithCurrent(ctx, inspect); err == nil {
		t.Fatal("replacement owner revived old lease")
	}
}

func TestCapabilityChecksCancellationBeforeAndAfterInspection(t *testing.T) {
	for _, fault := range []string{"before-request", "during-request", "lifetime", "physical-after"} {
		t.Run(fault, func(t *testing.T) {
			life, stop := context.WithCancel(context.Background())
			defer stop()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			physical := true
			a, err := New(life, capabilityport.HistoryReadScope{
				ProfileID:         "profile",
				BackendGeneration: "current",
				OwnerID:           "owner",
			}, new(testGate), profileRoot(func() error {
				if !physical {
					return errors.New("root crossed")
				}
				return nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			l, err := a.AdmitHistoryRead(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if fault == "before-request" {
				cancel()
			}
			if fault == "lifetime" {
				stop()
			}
			err = l.WithCurrent(ctx, func(capabilityport.HistoryReadScope) error {
				if fault == "during-request" {
					cancel()
				}
				if fault == "physical-after" {
					physical = false
				}
				return nil
			})
			if err == nil {
				t.Fatal("late invalidation exposed read scope")
			}
		})
	}
}

func TestCapabilityConstructorRefusesInvalidInput(t *testing.T) {
	good := capabilityport.HistoryReadScope{
		ProfileID:         "profile",
		BackendGeneration: "current",
		OwnerID:           "owner",
	}
	live, stop := context.WithCancel(context.Background())
	defer stop()
	ended, end := context.WithCancel(context.Background())
	end()
	ok := profileRoot(func() error {
		return nil
	})
	gate := new(testGate)
	with := func(edit func(*capabilityport.HistoryReadScope)) capabilityport.HistoryReadScope {
		s := good
		edit(&s)
		return s
	}
	cases := []struct {
		name     string
		lifetime context.Context
		scope    capabilityport.HistoryReadScope
		gate     owner.Gate
		root     clientport.ProfileRoot
	}{
		{"nil lifetime", nil, good, gate, ok},
		{"ended lifetime", ended, good, gate, ok},
		{"empty profile", live, with(func(s *capabilityport.HistoryReadScope) { s.ProfileID = "" }), gate, ok},
		{"empty generation", live, with(func(s *capabilityport.HistoryReadScope) { s.BackendGeneration = "" }), gate, ok},
		{"empty owner", live, with(func(s *capabilityport.HistoryReadScope) { s.OwnerID = "" }), gate, ok},
		{"profile with space", live, with(func(s *capabilityport.HistoryReadScope) { s.ProfileID = "a b" }), gate, ok},
		{"generation with newline", live, with(func(s *capabilityport.HistoryReadScope) { s.BackendGeneration = "a\nb" }), gate, ok},
		{"owner with NUL", live, with(func(s *capabilityport.HistoryReadScope) { s.OwnerID = "a\x00b" }), gate, ok},
		{"profile too long", live, with(func(s *capabilityport.HistoryReadScope) { s.ProfileID = strings.Repeat("a", 121) }), gate, ok},
		{"nil gate", live, good, nil, ok},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, err := New(c.lifetime, c.scope, c.gate, c.root)
			if a != nil || err == nil || err.Error() != "chat_history_authority_invalid" {
				t.Fatal("invalid construction was admitted", a, err)
			}
		})
	}
	t.Run("qualify failure", func(t *testing.T) {
		boom := errors.New("root changed")
		a, err := New(live, good, new(testGate), profileRoot(func() error { return boom }))
		if a != nil || !errors.Is(err, boom) {
			t.Fatal("failed qualification was admitted", a, err)
		}
	})
	t.Run("qualified at construction", func(t *testing.T) {
		calls := 0
		a, err := New(live, good, new(testGate), profileRoot(func() error { calls++; return nil }))
		if err != nil || a == nil || calls != 1 {
			t.Fatal("construction did not qualify exactly once", a, err, calls)
		}
	})
}

func TestCapabilityQualificationFailureBeforeAndAfterInspection(t *testing.T) {
	scope := capabilityport.HistoryReadScope{
		ProfileID:         "profile",
		BackendGeneration: "current",
		OwnerID:           "owner",
	}
	boom := errors.New("root changed")
	for _, failAt := range []int{1, 2} {
		calls, armed := 0, false
		a, err := New(context.Background(), scope, new(testGate), profileRoot(func() error {
			if !armed {
				return nil
			}
			calls++
			if calls == failAt {
				return boom
			}
			return nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		l, err := a.AdmitHistoryRead(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		armed = true
		inspected := 0
		err = l.WithCurrent(context.Background(), func(capabilityport.HistoryReadScope) error { inspected++; return nil })
		if !errors.Is(err, boom) || (failAt == 1 && inspected != 0) || (failAt == 2 && inspected != 1) {
			t.Fatal("qualification failure was not honoured", failAt, inspected, err)
		}
	}
}

// A request that ends during the inspection is refused with the unavailable
// code, never with the callback's success.
func TestCapabilityRequestEndingDuringInspectionIsUnavailable(t *testing.T) {
	scope := capabilityport.HistoryReadScope{
		ProfileID:         "profile",
		BackendGeneration: "current",
		OwnerID:           "owner",
	}
	a, err := New(context.Background(), scope, new(testGate), profileRoot(func() error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l, err := a.AdmitHistoryRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = l.WithCurrent(ctx, func(capabilityport.HistoryReadScope) error { cancel(); return nil })
	if err == nil || err.Error() != "chat_history_authority_unavailable" {
		t.Fatal("request ending during inspection was admitted", err)
	}
}

// A copied handle shares the revocation state: closing either copy refuses
// both handles and every lease issued before, while the lifetime is still live.
func TestCapabilityCopiesShareRevocation(t *testing.T) {
	for _, closeCopy := range []bool{false, true} {
		a, err := New(context.Background(), capabilityport.HistoryReadScope{
			ProfileID:         "profile",
			BackendGeneration: "current",
			OwnerID:           "owner",
		}, new(testGate), profileRoot(func() error { return nil }))
		if err != nil {
			t.Fatal(err)
		}
		copied := *a
		fromOriginal, err := a.AdmitHistoryRead(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		fromCopy, err := copied.AdmitHistoryRead(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if closeCopy {
			copied.Close()
		} else {
			a.Close()
		}
		for _, h := range []*Capability{a, &copied} {
			if _, err := h.AdmitHistoryRead(context.Background()); err == nil || err.Error() != "chat_history_authority_unavailable" {
				t.Fatal("a copy admitted a read after close", closeCopy, err)
			}
		}
		for _, l := range []capabilityport.HistoryReadLease{fromOriginal, fromCopy} {
			if err := l.WithCurrent(context.Background(), func(capabilityport.HistoryReadScope) error { return nil }); err == nil || err.Error() != "chat_history_authority_unavailable" {
				t.Fatal("an earlier lease stayed usable after close", closeCopy, err)
			}
		}
	}
	var zero Capability
	if _, err := zero.AdmitHistoryRead(context.Background()); err == nil {
		t.Fatal("zero authority admitted a read")
	}
	zero.Close()
}

// watchedGate reports every Lock attempt before it blocks, so a test can see a
// caller waiting on the same gate that an inspection holds.
type watchedGate struct {
	sync.Mutex
	attempts chan struct{}
}

func (g *watchedGate) Lock() {
	g.attempts <- struct{}{}
	g.Mutex.Lock()
}

// attempted waits for the next Lock attempt; a caller that never takes the
// gate fails the test instead of hanging it.
func (g *watchedGate) attempted(t *testing.T, who string) {
	t.Helper()
	select {
	case <-g.attempts:
	case <-time.After(10 * time.Second):
		t.Fatal(who, "never tried the shared gate")
	}
}
