package operation

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/domain/ledger"
)

const wait = 5 * time.Second

var errUnavailable = errors.New("unavailable")

// probeGate is a Gate that knows whether it is held and can run a hook after
// each release, outside the lock.
type probeGate struct {
	mu      sync.Mutex
	held    atomic.Bool
	unlocks int
	// after runs after the n-th release; set before the gate is shared.
	after func(n int)
}

func (g *probeGate) Lock() { g.mu.Lock(); g.held.Store(true) }
func (g *probeGate) Unlock() {
	g.unlocks++
	n, after := g.unlocks, g.after
	g.held.Store(false)
	g.mu.Unlock()
	if after != nil {
		after(n)
	}
}
func (g *probeGate) TryLock() bool {
	if !g.mu.TryLock() {
		return false
	}
	g.held.Store(true)
	return true
}

// record is a ledger record double.
type record struct {
	pending, settled, scratch bool
	failure                   error
	owner                     string
}

func (r *record) Entry() ledger.Entry {
	return ledger.Entry{Phase: ledger.PhaseOf(r.pending, r.settled), Scratch: r.scratch}
}
func (r *record) Finish(o ledger.Outcome) {
	r.failure, r.pending, r.settled = o.Failure, o.Phase() == ledger.Pending, o.Phase() == ledger.Settled
}

// staging is the self-test state a ledger reads, guarded by its gate.
type staging struct {
	ready   bool
	pending bool
	parent  string
	// gate, when set, must be held on every read.
	gate *probeGate
	t    *testing.T
}

func (s *staging) check() {
	if s.gate != nil && !s.gate.held.Load() {
		s.t.Error("staging read without the ledger gate")
	}
}
func (s *staging) ports() Staging {
	return Staging{
		Ready:   func() bool { s.check(); return s.ready },
		Pending: func() bool { s.check(); return s.pending },
		Parent:  func() string { s.check(); return s.parent },
	}
}

// harness is one root claim set and one ledger, each over a probe gate.
type harness struct {
	root    *probeGate
	gate    *probeGate
	revoked bool
	// concurrent turns off the single-goroutine lock order check.
	concurrent bool
	claims     *Service
	ledger     *Ledger[*record]
	staging    *staging
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{root: &probeGate{}, gate: &probeGate{}}
	h.staging = &staging{ready: true, parent: string(ledger.SettledLedger), gate: h.gate, t: t}
	var err error
	h.claims, err = New(Dependencies{Gate: h.root, Revoked: func() bool {
		if !h.root.held.Load() {
			t.Error("revocation read without the claim gate")
		}
		if !h.concurrent && h.gate.held.Load() {
			t.Error("claim under the ledger gate")
		}
		return h.revoked
	}, Valid: func(id string) bool { return id != "" && id != "invalid" }, Unavailable: func() error { return errUnavailable }})
	if err != nil {
		t.Fatal(err)
	}
	h.ledger, err = NewLedger[*record](LedgerDependencies{Gate: h.gate, Claims: h.claims, Staging: h.staging.ports()})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// blocked reports that op is still waiting after a short grace period, then
// waits for it to finish once release runs.
func blocked(t *testing.T, op func(), release func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { op(); close(done) }()
	select {
	case <-done:
		release()
		t.Fatal("operation ran while the gate was held")
	case <-time.After(20 * time.Millisecond):
	}
	release()
	select {
	case <-done:
	case <-time.After(wait):
		t.Fatal("operation did not finish after the gate was released")
	}
}
