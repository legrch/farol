package ledger

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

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
	// onRevoked, when set, runs inside the claim's revocation read.
	onRevoked func()
	claims    *claim.Capability
	ledger    *book[*record]
	staging   *staging
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{root: &probeGate{}, gate: &probeGate{}}
	h.staging = &staging{ready: true, parent: string(ledger.SettledLedger), gate: h.gate, t: t}
	var err error
	h.claims, err = claim.New(claim.Dependencies{Gate: h.root, Revoked: func() bool {
		if !h.root.held.Load() {
			t.Error("revocation read without the claim gate")
		}
		if !h.concurrent && h.gate.held.Load() {
			t.Error("claim under the ledger gate")
		}
		if h.onRevoked != nil {
			h.onRevoked()
		}
		return h.revoked
	}, Valid: func(id string) bool { return id != "" && id != "invalid" }, Unavailable: func() error { return errUnavailable }})
	if err != nil {
		t.Fatal(err)
	}
	h.ledger, err = newBook[*record](Dependencies{Gate: h.gate, Claims: h.claims, Staging: h.staging.ports()})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestNewLedgerRequiresEveryPort(t *testing.T) {
	h := newHarness(t)
	ports := h.staging.ports()
	for name, d := range map[string]Dependencies{
		"gate":    {Claims: h.claims, Staging: ports},
		"claims":  {Gate: h.gate, Staging: ports},
		"ready":   {Gate: h.gate, Claims: h.claims, Staging: Staging{Pending: ports.Pending, Parent: ports.Parent, Retire: ports.Retire}},
		"pending": {Gate: h.gate, Claims: h.claims, Staging: Staging{Ready: ports.Ready, Parent: ports.Parent, Retire: ports.Retire}},
		"parent":  {Gate: h.gate, Claims: h.claims, Staging: Staging{Ready: ports.Ready, Pending: ports.Pending, Retire: ports.Retire}},
		"retire":  {Gate: h.gate, Claims: h.claims, Staging: Staging{Ready: ports.Ready, Pending: ports.Pending, Parent: ports.Parent}},
	} {
		if l, err := newBook[*record](d); !errors.Is(err, errDependencies) || l != nil {
			t.Fatal(name, err)
		}
	}
}

// A key holding no record reads as Missing, never as the record's own entry.
func TestLedgerEntriesReadMissingRecords(t *testing.T) {
	h := newHarness(t)
	LedgerFixtureOf(h.ledger).Records()["missing"] = nil
	LedgerFixtureOf(h.ledger).Records()["pending"] = &record{pending: true, scratch: true}
	var missing, pending int
	h.gate.Lock()
	h.ledger.entries(func(e ledger.Entry) bool {
		if e.Missing {
			missing++
		} else if e.Phase == ledger.Pending && e.Scratch {
			pending++
		}
		return true
	})
	scratch := h.ledger.scratchPending()
	h.gate.Unlock()
	if missing != 1 || pending != 1 || !scratch {
		t.Fatal(missing, pending, scratch)
	}
}
