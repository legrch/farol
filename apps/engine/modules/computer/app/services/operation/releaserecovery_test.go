package operation

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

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
