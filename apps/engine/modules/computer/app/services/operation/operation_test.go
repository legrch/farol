package operation

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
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
	// attempt, when armed, is closed by the next Lock just before it waits.
	attempt atomic.Pointer[chan struct{}]
}

func (g *probeGate) Lock() {
	if attempt := g.attempt.Swap(nil); attempt != nil {
		close(*attempt)
	}
	g.mu.Lock()
	g.held.Store(true)
}

// armAttempt arms a one-shot signal that the next Lock of this gate fires
// just before it waits for the mutex.
func (g *probeGate) armAttempt() <-chan struct{} {
	attempt := make(chan struct{})
	g.attempt.Store(&attempt)
	return attempt
}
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

// Rest: this double stays in memory.
func (r *record) Rest() (*record, bool) { return nil, false }

// staging is the self-test state a ledger reads, guarded by its gate.
type staging struct {
	ready   bool
	pending bool
	parent  string
	// busy is what Retire reports; retired counts its calls and abandon is
	// the operation ID whose record it reads.
	busy    bool
	retired int
	abandon string
	read    ledger.Entry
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
		Retire: func(entry func(string) ledger.Entry) bool {
			s.check()
			s.retired++
			if s.abandon != "" {
				s.read = entry(s.abandon)
			}
			return s.busy
		},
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

// blocked requires op to wait for gate, which the caller holds, then runs
// release and waits for op to finish.
func blocked(t *testing.T, gate *probeGate, op func(), release func()) {
	t.Helper()
	if err := awaitBlocked(gate, op, release); err != nil {
		t.Fatal(err)
	}
}

// awaitBlocked arms a one-shot signal on gate, which the caller holds, and
// starts op. Op must reach Lock of that exact gate: an op that finishes
// first, or never attempts the gate within the bound, is an error. Silence
// alone is never taken as proof that op waits. After the attempt the gate is
// released and op must finish. Release runs exactly once on every path.
func awaitBlocked(gate *probeGate, op func(), release func()) error {
	attempted := gate.armAttempt()
	done := make(chan struct{})
	go func() { op(); close(done) }()
	select {
	case <-done:
		release()
		return errors.New("operation finished without attempting the held gate")
	case <-attempted:
	case <-time.After(wait):
		release()
		return errors.New("operation never attempted the held gate")
	}
	select {
	case <-done:
		release()
		return errors.New("operation passed the held gate")
	default:
	}
	release()
	select {
	case <-done:
		return nil
	case <-time.After(wait):
		return errors.New("operation did not finish after the gate was released")
	}
}

// Negative control: a worker that never touches the gate but finishes late
// is refused, however long it stays silent first. A worker that takes the
// gate passes.
func TestBlockedRequiresAnAttemptOnTheHeldGate(t *testing.T) {
	gate := &probeGate{}
	gate.Lock()
	if err := awaitBlocked(gate, func() { time.Sleep(50 * time.Millisecond) }, gate.Unlock); err == nil {
		t.Fatal("a delayed worker that bypassed the gate passed")
	}
	if gate.held.Load() {
		t.Fatal("the refusal did not release the gate")
	}
	gate.Lock()
	if err := awaitBlocked(gate, func() { gate.Lock(); gate.Unlock() }, gate.Unlock); err != nil {
		t.Fatal("a worker that waited for the gate was refused", err)
	}
}
