package operation

import (
	"context"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func disposition(t *testing.T, h *harness, reserved bool) ledger.Disposition {
	t.Helper()
	out, err := h.ledger.RecoveryDisposition(context.Background(), RecoveryDispositionQuery{Reserved: reserved})
	if err != nil {
		t.Fatal(err)
	}
	return out.Disposition
}

func TestRecoveryReservationHoldsTheLedger(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if disposition(t, h, false) != ledger.SettledLedger || !reserve(t, h) {
		t.Fatal("settled ledger refused the reservation")
	}
	if disposition(t, h, true) != ledger.SettledLedger || disposition(t, h, false) != ledger.Unavailable {
		t.Fatal("reservation was not the one asked about")
	}
	if reserve(t, h) {
		t.Fatal("ledger reserved twice")
	}
	if out, err := admit(h, "op", &record{pending: true}); err != nil || out.Refusal != ledger.Reserved || FixtureOf(h.claims).Len() != 0 {
		t.Fatal("reserved ledger admitted an edit", out, err)
	}
	if _, err := h.ledger.ReleaseRecovery(ctx, ReleaseRecoveryCommand{}); err != nil {
		t.Fatal(err)
	}
	state := LedgerFixtureOf(h.ledger).State()
	if state.Reserved || state.Frozen || disposition(t, h, false) != ledger.SettledLedger {
		t.Fatal("release froze or kept the ledger", *state)
	}
	if out, err := admit(h, "op", &record{pending: true}); err != nil || out.Admission == nil {
		t.Fatal("released ledger refused an edit", out, err)
	}
}

func TestRecoveryReservationRefusesUnsettledLedger(t *testing.T) {
	for name, test := range map[string]struct {
		arrange func(*harness)
		want    ledger.Disposition
	}{
		"pending":   {func(h *harness) { LedgerFixtureOf(h.ledger).Records()["op"] = &record{pending: true} }, ledger.PendingOperation},
		"unsettled": {func(h *harness) { LedgerFixtureOf(h.ledger).Records()["op"] = &record{} }, ledger.OperationUnknown},
		"missing":   {func(h *harness) { LedgerFixtureOf(h.ledger).Records()["op"] = nil }, ledger.OperationUnknown},
		"staging":   {func(h *harness) { h.staging.pending = true }, ledger.PendingOperation},
		"parent":    {func(h *harness) { h.staging.parent = string(ledger.OperationUnknown) }, ledger.OperationUnknown},
		"not ready": {func(h *harness) { h.staging.ready = false }, ledger.Unavailable},
		"frozen":    {func(h *harness) { LedgerFixtureOf(h.ledger).State().Frozen = true }, ledger.Unavailable},
		"draining":  {func(h *harness) { LedgerFixtureOf(h.ledger).State().Draining = true }, ledger.Unavailable},
	} {
		h := newHarness(t)
		test.arrange(h)
		if got := disposition(t, h, false); got != test.want {
			t.Fatal(name, got)
		}
		if reserve(t, h) || LedgerFixtureOf(h.ledger).State().Reserved {
			t.Fatal(name, "unsettled ledger was reserved")
		}
	}
}

// R11, reservation first: an edit admitted after a reservation is refused
// with nothing recorded or claimed.
func TestRecoveryReservationBeforeAdmission(t *testing.T) {
	h := newHarness(t)
	if !reserve(t, h) {
		t.Fatal("reservation refused")
	}
	out, err := admit(h, "op", &record{pending: true})
	if err != nil || out.Refusal != ledger.Reserved || len(LedgerFixtureOf(h.ledger).Records()) != 0 || FixtureOf(h.claims).Len() != 0 {
		t.Fatal(out, err)
	}
}

// R11, admission first: a pending edit refuses the reservation until it
// settles.
func TestRecoveryReservationAfterAdmission(t *testing.T) {
	h := newHarness(t)
	out, err := admit(h, "op", &record{pending: true})
	if err != nil || out.Admission == nil {
		t.Fatal(out, err)
	}
	if reserve(t, h) {
		t.Fatal("pending edit was reserved over")
	}
	if _, err := out.Admission.Finish(context.Background(), FinishCommand[*record]{Outcome: ledger.Outcome{Settled: true}}); err != nil {
		t.Fatal(err)
	}
	if !reserve(t, h) {
		t.Fatal("settled edit refused the reservation")
	}
}

// R11 under contention: both wait at the ledger gate, released together;
// whichever runs first, exactly one of them succeeds.
func TestRecoveryReservationAndAdmissionRace(t *testing.T) {
	for range 64 {
		h := newHarness(t)
		h.concurrent = true
		h.gate.Lock()
		var wg sync.WaitGroup
		var admitted, reserved bool
		wg.Go(func() {
			out, err := admit(h, "op", &record{pending: true})
			admitted = err == nil && out.Admission != nil
		})
		wg.Go(func() { reserved = reserve(t, h) })
		h.gate.Unlock()
		wg.Wait()
		if admitted == reserved {
			t.Fatal("admission and reservation", admitted, reserved)
		}
	}
}
