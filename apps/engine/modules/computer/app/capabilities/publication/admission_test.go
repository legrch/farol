package publication

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

// Pure concurrency doubles; no filesystem, approval, journal or live admission.
type activationCurrent struct {
	calls int
}

func (c *activationCurrent) WithCurrent(_ context.Context, inspect func(*authority.Binding) error) error {
	c.calls++
	return inspect(&authority.Binding{})
}

func admission(t *testing.T, s *Capability, fence uint64, current peerport.CurrentTaskAdmission) peerport.CurrentTaskAdmission {
	t.Helper()
	return s.Admission(capabilityport.AdmissionParams{
		Fence:   fence,
		Current: current,
	})
}

// activate commits an admission that installs nothing.
func activate(s *Capability, fence uint64) error {
	return s.Commit(capabilityport.CommitParams{
		Fence:    fence,
		Activate: true,
		Install:  nil,
	})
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

func (g *attemptGate) TryLock() bool {
	return g.h.fence.TryLock()
}

func (g *attemptGate) Unlock() {
	g.h.fence.Unlock()
}

// The fence is held across inspect, so a withdrawal that reaches the fence
// during a disclosure waits for it.
func TestActivationSerializesWithdrawalWithCurrentDisclosure(t *testing.T) {
	h := &harness{}
	fenceGate := &attemptGate{
		h:        h,
		attempts: make(chan struct{}, 1),
	}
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
	g.activation.Revision, g.activation.Active = math.MaxUint64, true
	if _, err := g.withdraw(); err == nil || g.activation.Active || !g.activation.Exhausted {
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
		a       peerport.CurrentTaskAdmission
		ctx     context.Context
		inspect func(*authority.Binding) error
	}{
		"current": {admission(t, h.svc, fence, nil), context.Background(), ok},
		"context": {admission(t, h.svc, fence, new(activationCurrent)), none, ok},
		"inspect": {admission(t, h.svc, fence, new(activationCurrent)), context.Background(), nil},
	} {
		if err := c.a.WithCurrent(c.ctx, c.inspect); !refusal.Is(err, workspace.Unavailable()) {
			t.Fatal(name, err)
		}
	}
	if err := admission(t, h.svc, fence, new(activationCurrent)).WithCurrent(ended, ok); err == nil || errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal("ended context", err)
	}
}
