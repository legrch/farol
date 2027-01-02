package ledger

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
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
	pending bool
	settled bool
	failure error
	owner   string
}

func (r *record) Entry() ledger.Entry {
	return ledger.Entry{
		Edit:  &ledger.Edit{},
		Phase: ledger.PhaseOf(r.pending, r.settled),
	}
}
func (r *record) Finish(o ledger.Outcome) {
	r.failure, r.pending, r.settled = o.Failure, o.Phase() == ledger.Pending, o.Phase() == ledger.Settled
}

// Rest: this double stays in memory.
func (r *record) Rest() (*record, bool) { return nil, false }

// probe is the readiness a ledger reads, guarded by its gate.
type probe struct {
	ready bool
	// gate, when set, must be held on every read.
	gate *probeGate
	t    *testing.T
}

func (p *probe) port() func() bool {
	return func() bool {
		if p.gate != nil && !p.gate.held.Load() {
			p.t.Error("readiness read without the ledger gate")
		}
		return p.ready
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
	claims    *claimcap.Capability
	// asked is every ID the claim set was asked to claim before a revocation.
	asked  []string
	ledger *book[*record]
	probe  *probe
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		root: &probeGate{},
		gate: &probeGate{},
	}
	h.probe = &probe{
		ready: true,
		gate:  h.gate,
		t:     t,
	}
	var err error
	h.claims, err = claimcap.New(claimcap.Deps{
		Gate: h.root,
		Revoked: func() bool {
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
		},
		Valid: func(id string) bool {
			h.asked = append(h.asked, id)
			return id != "" && id != "invalid"
		},
		Unavailable: func() error { return errUnavailable },
	})
	if err != nil {
		t.Fatal(err)
	}
	h.ledger, err = newBook[*record](Deps{
		Gate:   h.gate,
		Claims: h.claims,
		Ready:  h.probe.port(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// spent claims id and reports the refusal, which an ID claimed before gets.
func (h *harness) spent(id string) bool {
	_, err := h.claims.Claim(context.Background(), claimcap.ClaimCommand{OperationID: id})
	return err != nil
}

func TestNewLedgerRequiresEveryPort(t *testing.T) {
	h := newHarness(t)
	ready := h.probe.port()
	for name, d := range map[string]Deps{
		"gate":   {Claims: h.claims, Ready: ready},
		"claims": {Gate: h.gate, Ready: ready},
		"ready":  {Gate: h.gate, Claims: h.claims},
	} {
		if l, err := newBook[*record](d); !errors.Is(err, errDependencies) || l != nil {
			t.Fatal(name, err)
		}
	}
}

// under runs fn with the gate of l held, so that a test reads and sets the
// ledger's own state under the lock that guards it.
func under[P recorded[P]](l *book[P], fn func()) {
	l.gate.Lock()
	defer l.gate.Unlock()
	fn()
}

// A key holding no record reads as Missing, never as the record's own entry.
func TestLedgerEntriesReadMissingRecords(t *testing.T) {
	h := newHarness(t)
	under(h.ledger, func() {
		h.ledger.records["missing"] = nil
		h.ledger.records["pending"] = &record{pending: true}
	})
	var missing, pending int
	h.gate.Lock()
	h.ledger.entries(func(e ledger.Entry) bool {
		if e.Missing {
			missing++
		} else if e.Phase == ledger.Pending {
			pending++
		}
		return true
	})
	h.gate.Unlock()
	if missing != 1 || pending != 1 {
		t.Fatal(missing, pending)
	}
}
