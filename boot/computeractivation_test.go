package boot

import (
	"context"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"

	computerport "github.com/legrch/farol/modules/computer/app/port"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
)

// Pure concurrency doubles; no filesystem, approval, journal or live admission.
type activationCurrent struct{ calls int }

func (c *activationCurrent) WithCurrent(_ context.Context, inspect func(*computerport.TaskBinding) error) error {
	c.calls++
	return inspect(&computerport.TaskBinding{})
}
func TestActivationNeverRevivesAnOldLease(t *testing.T) {
	g := new(activationFence)
	current := new(activationCurrent)
	first, err := g.deactivate()
	if err != nil {
		t.Fatal(err)
	}
	old := &activatedAdmission{guard: g, fence: first, current: current}
	inspect := func(*computerport.TaskBinding) error { return nil }
	if old.WithCurrent(context.Background(), inspect) == nil {
		t.Fatal("inactive route admitted")
	}
	if err := g.activate(first); err != nil {
		t.Fatal(err)
	}
	if err := old.WithCurrent(context.Background(), inspect); err != nil {
		t.Fatal(err)
	}
	second, err := g.deactivate()
	if err != nil {
		t.Fatal(err)
	}
	if g.activate(first) == nil {
		t.Fatal("stale activation")
	}
	if err := g.activate(second); err != nil {
		t.Fatal(err)
	}
	if old.WithCurrent(context.Background(), inspect) == nil || current.calls != 1 {
		t.Fatal("reactivation revived prior lease")
	}
	fresh := &activatedAdmission{guard: g, fence: second, current: current}
	if err := fresh.WithCurrent(context.Background(), inspect); err != nil {
		t.Fatal(err)
	}
}
func TestActivationSerializesWithdrawalWithCurrentDisclosure(t *testing.T) {
	g := new(activationFence)
	fence, _ := g.deactivate()
	_ = g.activate(fence)
	a := &activatedAdmission{guard: g, fence: fence, current: new(activationCurrent)}
	entered, release, withdone, deactivated := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var wait sync.WaitGroup
	wait.Add(2)
	go func() {
		defer wait.Done()
		defer close(withdone)
		_ = a.WithCurrent(context.Background(), func(*computerport.TaskBinding) error { close(entered); <-release; return nil })
	}()
	<-entered
	go func() { defer wait.Done(); _, _ = g.deactivate(); close(deactivated) }()
	select {
	case <-deactivated:
		t.Fatal("withdrawal crossed current callback")
	default:
	}
	close(release)
	<-withdone
	<-deactivated
	wait.Wait()
	if a.WithCurrent(context.Background(), func(*computerport.TaskBinding) error { return nil }) == nil {
		t.Fatal("withdrawn route disclosed")
	}
}
func TestActivationExhaustionAndInvalidCallbacksFailClosed(t *testing.T) {
	g := &activationFence{revision: math.MaxUint64, active: true}
	if _, err := g.deactivate(); err == nil || g.active || !g.exhausted {
		t.Fatal("exhaustion")
	}
	if g.activate(math.MaxUint64) == nil {
		t.Fatal("exhausted activation")
	}
	var a *activatedAdmission
	if a.WithCurrent(context.Background(), func(*computerport.TaskBinding) error { return nil }) == nil {
		t.Fatal("nil gate")
	}
}

// P10b pin. Every state of the activation fence and every transition the
// root publication service must keep: deactivate advances the revision and
// withdraws, inactive accepts only the exact current nonzero revision while
// withdrawn, activate admits that revision once, and the last revision
// exhausts the fence permanently. Every refusal is the one Store refusal.
func TestActivationFenceStatesAndTransitions(t *testing.T) {
	refused := workspacect.StoreUnavailable()
	g := new(activationFence)
	if g.inactive(0) || g.activate(0) == nil || g.revision != 0 || g.active || g.exhausted {
		t.Fatal("fresh fence admitted revision zero")
	}
	first, err := g.deactivate()
	if err != nil || first != 1 || !g.inactive(1) || g.inactive(0) || g.inactive(2) {
		t.Fatal("first withdrawal", first, err)
	}
	if err := g.activate(1); err != nil || !g.active || g.inactive(1) {
		t.Fatal("exact activation", err)
	}
	if err := g.activate(1); !reflect.DeepEqual(err, refused) {
		t.Fatal("second activation of one revision", err)
	}
	second, err := g.deactivate()
	if err != nil || second != 2 || g.active || !g.inactive(2) || g.inactive(1) {
		t.Fatal("withdrawal of an active fence", second, err)
	}
	if err := g.activate(1); !reflect.DeepEqual(err, refused) || g.active {
		t.Fatal("stale activation", err)
	}
	g.revision = math.MaxUint64 - 1
	last, err := g.deactivate()
	if err != nil || last != math.MaxUint64 || g.exhausted || !g.inactive(math.MaxUint64) {
		t.Fatal("last revision", last, err)
	}
	for range 2 {
		next, err := g.deactivate()
		if next != 0 || !reflect.DeepEqual(err, refused) || !g.exhausted || g.active || g.revision != math.MaxUint64 {
			t.Fatal("exhausted fence moved", next, err)
		}
	}
	if g.inactive(math.MaxUint64) || !reflect.DeepEqual(g.activate(math.MaxUint64), refused) {
		t.Fatal("exhausted fence admitted")
	}
}

// Lock witnesses for the P10b pins. A probe that wins a lock releases it at
// once; it never holds a lock the code under test waits for.
func mutexHeld(m *sync.Mutex) bool {
	if m.TryLock() {
		m.Unlock()
		return false
	}
	return true
}

// readHeld reports a read hold without a write hold.
func readHeld(m *sync.RWMutex) bool {
	if m.TryLock() {
		m.Unlock()
		return false
	}
	if m.TryRLock() {
		m.RUnlock()
		return true
	}
	return false
}

// writeHeld reports a write hold.
func writeHeld(m *sync.RWMutex) bool {
	if m.TryRLock() {
		m.RUnlock()
		return false
	}
	return true
}

// heldEventually waits until held reports true. It is the positive half of
// a lock-order witness: the code under test took a lock while the test holds
// one it orders after.
func heldEventually(t *testing.T, what string, held func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !held() {
		if time.Now().After(deadline) {
			t.Fatal(what, "was never held")
		}
		time.Sleep(time.Millisecond)
	}
}
