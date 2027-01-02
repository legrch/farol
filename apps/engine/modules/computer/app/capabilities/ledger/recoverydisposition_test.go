package ledger

import (
	"context"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func disposition(t *testing.T, h *harness, reserved bool) ledger.Disposition {
	t.Helper()
	out, err := h.ledger.recoveryDisposition(context.Background(), recoveryDispositionQuery{
		Client:   identity.ChatGPT,
		Reserved: reserved,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.Disposition
}

func TestRecoveryReservationRefusesUnsettledLedger(t *testing.T) {
	for name, test := range map[string]struct {
		arrange func(*harness)
		want    ledger.Disposition
	}{
		"pending":   {func(h *harness) { under(h.ledger, func() { h.ledger.records["op"] = &record{pending: true} }) }, ledger.PendingOperation},
		"unsettled": {func(h *harness) { under(h.ledger, func() { h.ledger.records["op"] = &record{} }) }, ledger.OperationUnknown},
		"missing":   {func(h *harness) { under(h.ledger, func() { h.ledger.records["op"] = nil }) }, ledger.OperationUnknown},
		"not ready": {func(h *harness) { h.probe.ready = false }, ledger.Unavailable},
		"frozen":    {func(h *harness) { under(h.ledger, func() { h.ledger.state.Frozen = true }) }, ledger.Unavailable},
		"draining":  {func(h *harness) { under(h.ledger, func() { h.ledger.state.Draining = true }) }, ledger.Unavailable},
	} {
		h := newHarness(t)
		test.arrange(h)
		if got := disposition(t, h, false); got != test.want {
			t.Fatal(name, got)
		}
		var reserved bool
		taken := reserve(t, h)
		under(h.ledger, func() { reserved = h.ledger.state.Reserved != "" })
		if taken || reserved {
			t.Fatal(name, "unsettled ledger was reserved")
		}
	}
}

// R11, admission first: a pending edit refuses the reservation until it
// settles.
func TestRecoveryReservationAfterAdmission(t *testing.T) {
	h := newHarness(t)
	_, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", &record{pending: true})
	if err != nil || admission == nil {
		t.Fatal(admission, err)
	}
	if reserve(t, h) {
		t.Fatal("pending edit was reserved over")
	}
	if err := admission.finish(ledger.Outcome{Settled: true}, nil); err != nil {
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
			_, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", &record{pending: true})
			admitted = err == nil && admission != nil
		})
		wg.Go(func() { reserved = reserve(t, h) })
		h.gate.Unlock()
		wg.Wait()
		if admitted == reserved {
			t.Fatal("admission and reservation", admitted, reserved)
		}
	}
}
