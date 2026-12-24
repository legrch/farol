package history

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

// testGate is the dedicated per-owner serialization the composition injects.
type testGate struct{ sync.Mutex }

func TestAuthorityPinsCurrentOwnerWithoutExecutionAuthority(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scope := capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	qualified := true
	a, err := New(ctx, scope, new(testGate), func() error {
		if !qualified {
			return errors.New("root changed")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	l, err := a.AdmitHistoryRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	inspect := func(actual capability.HistoryReadScope) error {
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
	next, err := New(ctx, capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "next", OwnerID: "other"}, new(testGate), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if err := l.WithCurrent(ctx, inspect); err == nil {
		t.Fatal("replacement owner revived old lease")
	}
}

func TestAuthorityChecksCancellationBeforeAndAfterInspection(t *testing.T) {
	for _, fault := range []string{"before-request", "during-request", "lifetime", "physical-after"} {
		t.Run(fault, func(t *testing.T) {
			life, stop := context.WithCancel(context.Background())
			defer stop()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			physical := true
			a, err := New(life, capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}, new(testGate), func() error {
				if !physical {
					return errors.New("root crossed")
				}
				return nil
			})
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
			err = l.WithCurrent(ctx, func(capability.HistoryReadScope) error {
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

func TestAuthorityConstructorRefusesInvalidInput(t *testing.T) {
	good := capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	live, stop := context.WithCancel(context.Background())
	defer stop()
	ended, end := context.WithCancel(context.Background())
	end()
	ok := func() error { return nil }
	gate := new(testGate)
	with := func(edit func(*capability.HistoryReadScope)) capability.HistoryReadScope {
		s := good
		edit(&s)
		return s
	}
	cases := []struct {
		name     string
		lifetime context.Context
		scope    capability.HistoryReadScope
		gate     owner.Gate
		qualify  func() error
	}{
		{"nil lifetime", nil, good, gate, ok},
		{"ended lifetime", ended, good, gate, ok},
		{"empty profile", live, with(func(s *capability.HistoryReadScope) { s.ProfileID = "" }), gate, ok},
		{"empty generation", live, with(func(s *capability.HistoryReadScope) { s.BackendGeneration = "" }), gate, ok},
		{"empty owner", live, with(func(s *capability.HistoryReadScope) { s.OwnerID = "" }), gate, ok},
		{"profile with space", live, with(func(s *capability.HistoryReadScope) { s.ProfileID = "a b" }), gate, ok},
		{"generation with newline", live, with(func(s *capability.HistoryReadScope) { s.BackendGeneration = "a\nb" }), gate, ok},
		{"owner with NUL", live, with(func(s *capability.HistoryReadScope) { s.OwnerID = "a\x00b" }), gate, ok},
		{"profile too long", live, with(func(s *capability.HistoryReadScope) { s.ProfileID = strings.Repeat("a", 121) }), gate, ok},
		{"nil gate", live, good, nil, ok},
		{"nil qualify", live, good, gate, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, err := New(c.lifetime, c.scope, c.gate, c.qualify)
			if a != nil || err == nil || err.Error() != "chat_history_authority_invalid" {
				t.Fatal("invalid construction was admitted", a, err)
			}
		})
	}
	t.Run("qualify failure", func(t *testing.T) {
		boom := errors.New("root changed")
		a, err := New(live, good, new(testGate), func() error { return boom })
		if a != nil || !errors.Is(err, boom) {
			t.Fatal("failed qualification was admitted", a, err)
		}
	})
	t.Run("qualified at construction", func(t *testing.T) {
		calls := 0
		a, err := New(live, good, new(testGate), func() error { calls++; return nil })
		if err != nil || a == nil || calls != 1 {
			t.Fatal("construction did not qualify exactly once", a, err, calls)
		}
	})
}

func TestAuthorityAdmissionRefusals(t *testing.T) {
	scope := capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	unavailable := func(t *testing.T, l capability.HistoryReadLease, err error) {
		t.Helper()
		if l != nil || err == nil || err.Error() != "chat_history_authority_unavailable" {
			t.Fatal("unavailable authority admitted a read", l, err)
		}
	}
	t.Run("after close", func(t *testing.T) {
		a, err := New(context.Background(), scope, new(testGate), func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		a.Close()
		l, err := a.AdmitHistoryRead(context.Background())
		unavailable(t, l, err)
	})
	t.Run("after lifetime ends", func(t *testing.T) {
		life, stop := context.WithCancel(context.Background())
		a, err := New(life, scope, new(testGate), func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		stop()
		l, err := a.AdmitHistoryRead(context.Background())
		unavailable(t, l, err)
	})
	t.Run("nil request context", func(t *testing.T) {
		a, err := New(context.Background(), scope, new(testGate), func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		l, err := a.AdmitHistoryRead(nil)
		unavailable(t, l, err)
	})
	t.Run("ended request context", func(t *testing.T) {
		a, err := New(context.Background(), scope, new(testGate), func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		l, err := a.AdmitHistoryRead(ctx)
		unavailable(t, l, err)
	})
	t.Run("nil authority", func(t *testing.T) {
		var a *Authority
		l, err := a.AdmitHistoryRead(context.Background())
		unavailable(t, l, err)
		a.Close()
	})
	t.Run("qualification fails at admission", func(t *testing.T) {
		boom := errors.New("root changed")
		failing := false
		a, err := New(context.Background(), scope, new(testGate), func() error {
			if failing {
				return boom
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		failing = true
		if l, err := a.AdmitHistoryRead(context.Background()); l != nil || !errors.Is(err, boom) {
			t.Fatal("failed qualification admitted a read", l, err)
		}
	})
}

func TestAuthorityWithCurrentRefusesUnusableLease(t *testing.T) {
	scope := capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	a, err := New(context.Background(), scope, new(testGate), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	l, err := a.AdmitHistoryRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	invalid := func(err error) {
		t.Helper()
		if err == nil || err.Error() != "chat_history_authority_invalid" {
			t.Fatal("unusable lease was honoured", err)
		}
	}
	var nilLease *lease
	invalid(nilLease.WithCurrent(context.Background(), func(capability.HistoryReadScope) error { t.Fatal("inspect ran"); return nil }))
	invalid((&lease{}).WithCurrent(context.Background(), func(capability.HistoryReadScope) error { t.Fatal("inspect ran"); return nil }))
	invalid(l.WithCurrent(context.Background(), nil))
}

// Qualification brackets the inspection: it runs once before and once after
// the callback, and the callback's own error is returned unchanged without a
// second qualification.
func TestAuthorityQualifiesAroundInspection(t *testing.T) {
	scope := capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	var order []string
	a, err := New(context.Background(), scope, new(testGate), func() error { order = append(order, "qualify"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	l, err := a.AdmitHistoryRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	order = nil
	if err := l.WithCurrent(context.Background(), func(capability.HistoryReadScope) error { order = append(order, "inspect"); return nil }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []string{"qualify", "inspect", "qualify"}) {
		t.Fatal("qualification did not bracket inspection", order)
	}
	order = nil
	boom := errors.New("inspect failed")
	if err := l.WithCurrent(context.Background(), func(capability.HistoryReadScope) error { order = append(order, "inspect"); return boom }); !errors.Is(err, boom) {
		t.Fatal("inspect error was replaced", err)
	}
	if !reflect.DeepEqual(order, []string{"qualify", "inspect"}) {
		t.Fatal("failed inspection qualified again", order)
	}
}

// A qualification failure before the inspection keeps the callback from
// running; one after it withholds the result with the qualification error.
func TestAuthorityQualificationFailureBeforeAndAfterInspection(t *testing.T) {
	scope := capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	boom := errors.New("root changed")
	for _, failAt := range []int{1, 2} {
		calls, armed := 0, false
		a, err := New(context.Background(), scope, new(testGate), func() error {
			if !armed {
				return nil
			}
			calls++
			if calls == failAt {
				return boom
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		l, err := a.AdmitHistoryRead(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		armed = true
		inspected := 0
		err = l.WithCurrent(context.Background(), func(capability.HistoryReadScope) error { inspected++; return nil })
		if !errors.Is(err, boom) || (failAt == 1 && inspected != 0) || (failAt == 2 && inspected != 1) {
			t.Fatal("qualification failure was not honoured", failAt, inspected, err)
		}
	}
}

// A request that ends during the inspection is refused with the unavailable
// code, never with the callback's success.
func TestAuthorityRequestEndingDuringInspectionIsUnavailable(t *testing.T) {
	scope := capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}
	a, err := New(context.Background(), scope, new(testGate), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l, err := a.AdmitHistoryRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = l.WithCurrent(ctx, func(capability.HistoryReadScope) error { cancel(); return nil })
	if err == nil || err.Error() != "chat_history_authority_unavailable" {
		t.Fatal("request ending during inspection was admitted", err)
	}
}

// A copied handle shares the revocation state: closing either copy refuses
// both handles and every lease issued before, while the lifetime is still live.
func TestAuthorityCopiesShareRevocation(t *testing.T) {
	for _, closeCopy := range []bool{false, true} {
		a, err := New(context.Background(), capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}, new(testGate), func() error { return nil })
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
		for _, h := range []*Authority{a, &copied} {
			if _, err := h.AdmitHistoryRead(context.Background()); err == nil || err.Error() != "chat_history_authority_unavailable" {
				t.Fatal("a copy admitted a read after close", closeCopy, err)
			}
		}
		for _, l := range []capability.HistoryReadLease{fromOriginal, fromCopy} {
			if err := l.WithCurrent(context.Background(), func(capability.HistoryReadScope) error { return nil }); err == nil || err.Error() != "chat_history_authority_unavailable" {
				t.Fatal("an earlier lease stayed usable after close", closeCopy, err)
			}
		}
	}
	var zero Authority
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

// Close through a copied handle waits for an active inspection on the shared
// gate; once it wins, no handle, earlier lease or waiting admission runs the
// qualifier or an inspection again, while the lifetime is still live.
func TestAuthorityCloseWaitsForInspectionAndThenRefusesEverything(t *testing.T) {
	gate := &watchedGate{attempts: make(chan struct{}, 16)}
	var qualifications int
	a, err := New(context.Background(), capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "current", OwnerID: "owner"}, gate, func() error {
		qualifications++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	l, err := a.AdmitHistoryRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	gate.attempted(t, "admission")
	copied := *a
	inside, release, inspected := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		inspected <- l.WithCurrent(context.Background(), func(capability.HistoryReadScope) error {
			close(inside)
			<-release
			return nil
		})
	}()
	<-inside
	gate.attempted(t, "inspection")
	closed := make(chan struct{})
	go func() { copied.Close(); close(closed) }()
	gate.attempted(t, "Close")
	admitted := make(chan capability.HistoryReadLease, 1)
	go func() {
		waiting, err := a.AdmitHistoryRead(context.Background())
		if err != nil {
			waiting = nil
		}
		admitted <- waiting
	}()
	gate.attempted(t, "waiting admission")
	select {
	case <-closed:
		t.Fatal("Close completed while an inspection held the gate")
	default:
	}
	close(release)
	if err := <-inspected; err != nil {
		t.Fatal("the inspection that held the gate lost its result", err)
	}
	<-closed
	waiting := <-admitted
	after := qualifications
	ran := false
	inspect := func(capability.HistoryReadScope) error { ran = true; return nil }
	leases := []capability.HistoryReadLease{l}
	if waiting != nil {
		leases = append(leases, waiting)
	}
	for _, lease := range leases {
		if err := lease.WithCurrent(context.Background(), inspect); err == nil {
			t.Fatal("a lease stayed usable after Close")
		}
	}
	for _, h := range []*Authority{a, &copied} {
		if _, err := h.AdmitHistoryRead(context.Background()); err == nil {
			t.Fatal("a handle admitted a read after Close")
		}
	}
	if ran || qualifications != after {
		t.Fatal("qualification or inspection ran after Close won", ran, qualifications-after)
	}
}
