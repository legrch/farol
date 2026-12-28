package publication

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
)

// Pure concurrency doubles; no filesystem, approval, journal or live admission.
type activationCurrent struct{ calls int }

func (c *activationCurrent) WithCurrent(_ context.Context, inspect func(*authority.Binding) error) error {
	c.calls++
	return inspect(&authority.Binding{})
}

func admission(t *testing.T, s *Service, fence uint64, current peer.CurrentTaskAdmission) peer.CurrentTaskAdmission {
	t.Helper()
	out, err := s.Admission(context.Background(), AdmissionQuery{Fence: fence, Current: current})
	if err != nil {
		t.Fatal(err)
	}
	return out.Admission
}

// activate commits an admission that installs nothing.
func activate(s *Service, fence uint64) error {
	_, err := s.Commit(context.Background(), CommitCommand{Fence: fence, Activate: true})
	return err
}

func inactive(s *Service, fence uint64) bool {
	out, _ := s.Inactive(context.Background(), InactiveQuery{Fence: fence})
	return out.Inactive
}

func TestActivationNeverRevivesAnOldLease(t *testing.T) {
	g := newHarness(t).svc
	current := new(activationCurrent)
	first, err := g.withdraw()
	if err != nil {
		t.Fatal(err)
	}
	old := admission(t, g, first, current)
	inspect := func(*authority.Binding) error { return nil }
	if old.WithCurrent(context.Background(), inspect) == nil {
		t.Fatal("inactive route admitted")
	}
	if err := activate(g, first); err != nil {
		t.Fatal(err)
	}
	if err := old.WithCurrent(context.Background(), inspect); err != nil {
		t.Fatal(err)
	}
	second, err := g.withdraw()
	if err != nil {
		t.Fatal(err)
	}
	if activate(g, first) == nil {
		t.Fatal("stale activation")
	}
	if err := activate(g, second); err != nil {
		t.Fatal(err)
	}
	if old.WithCurrent(context.Background(), inspect) == nil || current.calls != 1 {
		t.Fatal("reactivation revived prior lease")
	}
	fresh := admission(t, g, second, current)
	if err := fresh.WithCurrent(context.Background(), inspect); err != nil {
		t.Fatal(err)
	}
}

// attemptGate signals each lock attempt on the fence, before it waits.
type attemptGate struct {
	h        *harness
	attempts chan struct{}
}

func (g *attemptGate) Lock() {
	select {
	case g.attempts <- struct{}{}:
	default:
	}
	g.h.fence.Lock()
}
func (g *attemptGate) TryLock() bool { return g.h.fence.TryLock() }
func (g *attemptGate) Unlock()       { g.h.fence.Unlock() }

// The fence is held across inspect, so a withdrawal that reaches the fence
// during a disclosure waits for it.
func TestActivationSerializesWithdrawalWithCurrentDisclosure(t *testing.T) {
	h := &harness{}
	fenceGate := &attemptGate{h: h, attempts: make(chan struct{}, 1)}
	d := h.dependencies()
	d.Fence = fenceGate
	g, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	fence, _ := g.withdraw()
	_ = activate(g, fence)
	a := admission(t, g, fence, new(activationCurrent))
	entered, release, withdone, deactivated := make(chan bool), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var wait sync.WaitGroup
	wait.Add(1)
	go func() {
		defer wait.Done()
		defer close(withdone)
		_ = a.WithCurrent(context.Background(), func(*authority.Binding) error { entered <- mutexHeld(&h.fence); <-release; return nil })
	}()
	if held := <-entered; !held {
		close(release)
		wait.Wait()
		t.Fatal("inspect ran without the fence")
	}
	for len(fenceGate.attempts) > 0 {
		<-fenceGate.attempts
	}
	wait.Add(1)
	go func() { defer wait.Done(); _, _ = g.withdraw(); close(deactivated) }()
	select {
	case <-fenceGate.attempts:
	case <-time.After(10 * time.Second):
		close(release)
		wait.Wait()
		t.Fatal("withdrawal never reached the fence")
	}
	select {
	case <-deactivated:
		close(release)
		wait.Wait()
		t.Fatal("withdrawal crossed current callback")
	default:
	}
	close(release)
	<-withdone
	<-deactivated
	wait.Wait()
	if a.WithCurrent(context.Background(), func(*authority.Binding) error { return nil }) == nil {
		t.Fatal("withdrawn route disclosed")
	}
}

func TestActivationExhaustionAndInvalidCallbacksFailClosed(t *testing.T) {
	g := newHarness(t).svc
	g.revision, g.active = math.MaxUint64, true
	if _, err := g.withdraw(); err == nil || g.active || !g.exhausted {
		t.Fatal("exhaustion")
	}
	if activate(g, math.MaxUint64) == nil {
		t.Fatal("exhausted activation")
	}
	var a *activated
	if a.WithCurrent(context.Background(), func(*authority.Binding) error { return nil }) == nil {
		t.Fatal("nil gate")
	}
	fence, _ := newHarness(t).svc.withdraw()
	h := newHarness(t)
	_, _ = h.svc.withdraw()
	_ = activate(h.svc, fence)
	ok := func(*authority.Binding) error { return nil }
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	var none context.Context
	for name, c := range map[string]struct {
		a       peer.CurrentTaskAdmission
		ctx     context.Context
		inspect func(*authority.Binding) error
	}{
		"current": {admission(t, h.svc, fence, nil), context.Background(), ok},
		"context": {admission(t, h.svc, fence, new(activationCurrent)), none, ok},
		"inspect": {admission(t, h.svc, fence, new(activationCurrent)), context.Background(), nil},
	} {
		if err := c.a.WithCurrent(c.ctx, c.inspect); !errors.Is(err, errUnavailable) {
			t.Fatal(name, err)
		}
	}
	if err := admission(t, h.svc, fence, new(activationCurrent)).WithCurrent(ended, ok); err == nil || errors.Is(err, errUnavailable) {
		t.Fatal("ended context", err)
	}
}

// Every state of the activation fence and every transition: withdraw
// advances the revision and deactivates, inactive accepts only the exact
// current nonzero revision while withdrawn, activate admits that revision
// once, and the last revision exhausts the fence permanently. A withdrawal is
// refused as the Store is, and an activation as a crossed fence.
func TestActivationFenceStatesAndTransitions(t *testing.T) {
	refused := errUnavailable
	g := newHarness(t).svc
	if inactive(g, 0) || activate(g, 0) == nil || g.revision != 0 || g.active || g.exhausted {
		t.Fatal("fresh fence admitted revision zero")
	}
	first, err := g.withdraw()
	if err != nil || first != 1 || !inactive(g, 1) || inactive(g, 0) || inactive(g, 2) {
		t.Fatal("first withdrawal", first, err)
	}
	if err := activate(g, 1); err != nil || !g.active || inactive(g, 1) {
		t.Fatal("exact activation", err)
	}
	if err := activate(g, 1); !errors.Is(err, ErrCrossed) {
		t.Fatal("second activation of one revision", err)
	}
	second, err := g.withdraw()
	if err != nil || second != 2 || g.active || !inactive(g, 2) || inactive(g, 1) {
		t.Fatal("withdrawal of an active fence", second, err)
	}
	if err := activate(g, 1); !errors.Is(err, ErrCrossed) || g.active {
		t.Fatal("stale activation", err)
	}
	g.revision = math.MaxUint64 - 1
	last, err := g.withdraw()
	if err != nil || last != math.MaxUint64 || g.exhausted || !inactive(g, math.MaxUint64) {
		t.Fatal("last revision", last, err)
	}
	for range 2 {
		next, err := g.withdraw()
		if next != 0 || !errors.Is(err, refused) || !g.exhausted || g.active || g.revision != math.MaxUint64 {
			t.Fatal("exhausted fence moved", next, err)
		}
	}
	if inactive(g, math.MaxUint64) || !errors.Is(activate(g, math.MaxUint64), ErrCrossed) {
		t.Fatal("exhausted fence admitted")
	}
}

func TestActiveReportsOnlyTheExactActiveRevision(t *testing.T) {
	g := newHarness(t).svc
	active := func(fence uint64) bool {
		out, _ := g.Active(context.Background(), ActiveQuery{Fence: fence})
		return out.Active
	}
	fence, _ := g.withdraw()
	if active(fence) {
		t.Fatal("withdrawn fence active")
	}
	_ = activate(g, fence)
	if !active(fence) || active(fence+1) {
		t.Fatal("active revision")
	}
	g.exhausted = true
	if active(fence) {
		t.Fatal("exhausted fence active")
	}
}

// Commit installs under the fence and the root state gates and activates
// after the install; a fence that moved, activated or exhausted after the
// effect installs nothing and leaves the root unknown.
func TestCommitInstallsOrMarksTheRootUnknown(t *testing.T) {
	h := newHarness(t)
	fence, _ := h.svc.withdraw()
	var fenceHeld, stateHeld, activeDuring bool
	install := func() { fenceHeld, stateHeld, activeDuring = mutexHeld(&h.fence), mutexHeld(&h.state), h.svc.active }
	if _, err := h.svc.Commit(context.Background(), CommitCommand{Fence: fence, Install: install}); err != nil || !fenceHeld || !stateHeld || activeDuring || h.svc.active {
		t.Fatal("publication commit", err, fenceHeld, stateHeld)
	}
	if _, err := h.svc.Commit(context.Background(), CommitCommand{Fence: fence, Activate: true, Install: install}); err != nil || activeDuring || !h.svc.active || h.svc.unknown {
		t.Fatal("admission commit", err)
	}
	for name, edit := range map[string]func(*Service){
		"active":    func(s *Service) { s.active = true },
		"exhausted": func(s *Service) { s.exhausted = true },
		"moved":     func(s *Service) { s.revision++ },
	} {
		h := newHarness(t)
		fence, _ := h.svc.withdraw()
		edit(h.svc)
		installed := false
		_, err := h.svc.Commit(context.Background(), CommitCommand{Fence: fence, Activate: true, Install: func() { installed = true }})
		if !errors.Is(err, ErrCrossed) || installed || !h.svc.unknown || h.svc.revision < fence {
			t.Fatal(name, err, installed)
		}
		if mutexHeld(&h.fence) || mutexHeld(&h.state) {
			t.Fatal(name, "kept a gate")
		}
	}
	h = newHarness(t)
	fence, _ = h.svc.withdraw()
	if _, err := h.svc.Commit(context.Background(), CommitCommand{Fence: fence}); err != nil {
		t.Fatal("commit without install", err)
	}
}

// A fresh service has no withdrawn revision to commit at: revision zero is
// never installed or activated, and the root becomes unknown.
func TestCommitRefusesRevisionZeroOnAFreshService(t *testing.T) {
	h := newHarness(t)
	installed := false
	_, err := h.svc.Commit(context.Background(), CommitCommand{Fence: 0, Activate: true, Install: func() { installed = true }})
	active, _ := h.svc.Active(context.Background(), ActiveQuery{Fence: 0})
	if !errors.Is(err, ErrCrossed) || installed || active.Active || h.svc.active || !h.svc.unknown || h.svc.revision != 0 {
		t.Fatal("revision zero committed", err, installed, active.Active)
	}
}
