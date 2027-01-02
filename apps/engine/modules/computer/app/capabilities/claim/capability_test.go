package claim

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const wait = 5 * time.Second

var errUnavailable = errors.New("unavailable")

// probeGate is a Gate that knows whether it is held.
type probeGate struct {
	mu   sync.Mutex
	held atomic.Bool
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
	g.held.Store(false)
	g.mu.Unlock()
}

// harness is one root claim set over a probe gate.
type harness struct {
	root    *probeGate
	revoked bool
	claims  *Capability
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{root: &probeGate{}}
	var err error
	h.claims, err = New(Deps{
		Gate: h.root,
		Revoked: func() bool {
			if !h.root.held.Load() {
				t.Error("revocation read without the claim gate")
			}
			return h.revoked
		},
		Valid:       func(id string) bool { return id != "" && id != "invalid" },
		Unavailable: func() error { return errUnavailable },
	})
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

func TestNewRequiresEveryPort(t *testing.T) {
	full := Deps{
		Gate:        &probeGate{},
		Revoked:     func() bool { return false },
		Valid:       func(string) bool { return true },
		Unavailable: func() error { return errUnavailable },
	}
	for name, d := range map[string]Deps{
		"gate":        {Revoked: full.Revoked, Valid: full.Valid, Unavailable: full.Unavailable},
		"revoked":     {Gate: full.Gate, Valid: full.Valid, Unavailable: full.Unavailable},
		"valid":       {Gate: full.Gate, Revoked: full.Revoked, Unavailable: full.Unavailable},
		"unavailable": {Gate: full.Gate, Revoked: full.Revoked, Valid: full.Valid},
	} {
		if s, err := New(d); !errors.Is(err, errDependencies) || s != nil {
			t.Fatal(name, err)
		}
	}
	if s, err := New(full); err != nil || s == nil {
		t.Fatal(err)
	}
}
