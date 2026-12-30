package operation

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestFixtureReadsWithoutTheGates(t *testing.T) {
	h := newHarness(t)
	if _, _, err := h.ledger.admitSettingsEdit(context.Background(), "op", &record{pending: true, scratch: true}); err != nil {
		t.Fatal(err)
	}
	h.root.Lock()
	h.gate.Lock()
	claims, f := FixtureOf(h.claims), LedgerFixtureOf(h.ledger)
	if claims.Len() != 1 || claims.State("op") != fence.Pending || len(f.Records()) != 1 || f.Gate() != Gate(h.gate) {
		t.Fatal("fixture reads")
	}
	f.State().Draining = true
	if !f.ScratchPending() || f.Disposition(false) != ledger.Unavailable || f.TryLock() {
		t.Fatal("fixture probes")
	}
	h.gate.Unlock()
	h.root.Unlock()
	if !f.TryLock() || !h.gate.held.Load() {
		t.Fatal("free gate not taken")
	}
	f.Gate().Unlock()
	if out, err := h.ledger.RecoveryDisposition(context.Background(), RecoveryDispositionQuery{}); err != nil || out.Disposition != ledger.Unavailable {
		t.Fatal(out, err)
	}
}

// LedgerFixture is the same test seam over one Ledger: its live records,
// its admission state and its Gate, all without taking the Gate.
type LedgerFixture[P Record[P]] struct{ l *Ledger[P] }

// LedgerFixtureOf returns the test seam of l.
func LedgerFixtureOf[P Record[P]](l *Ledger[P]) LedgerFixture[P] { return LedgerFixture[P]{l: l} }

// Records is the ledger's live record map.
func (f LedgerFixture[P]) Records() map[string]P { return f.l.records }

// State is the ledger's live admission state.
func (f LedgerFixture[P]) State() *ledger.State { return &f.l.state }

// Gate is the ledger's one lock.
func (f LedgerFixture[P]) Gate() Gate { return f.l.gate }

// TryLock takes the Gate when it is free and reports whether it did. The Gate
// must have a TryLock of its own.
func (f LedgerFixture[P]) TryLock() bool {
	return f.l.gate.(interface{ TryLock() bool }).TryLock()
}

// Disposition judges the ledger as RecoveryDisposition does, without taking
// the Gate.
func (f LedgerFixture[P]) Disposition(reserved bool) ledger.Disposition {
	return f.l.disposition(reserved)
}

// ScratchPending reports a self-test scratch admission in progress, without
// taking the Gate.
func (f LedgerFixture[P]) ScratchPending() bool { return f.l.scratchPending() }
