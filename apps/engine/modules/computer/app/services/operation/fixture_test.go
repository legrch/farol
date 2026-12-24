package operation

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestFixtureReadsWithoutTheGates(t *testing.T) {
	h := newHarness(t)
	if _, err := admit(h, "op", &record{pending: true, scratch: true}); err != nil {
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
