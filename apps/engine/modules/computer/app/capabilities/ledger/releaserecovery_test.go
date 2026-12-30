package ledger

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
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
	if refusal, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", &record{pending: true}); err != nil || refusal != ledger.Reserved || admission != nil || claim.FixtureOf(h.claims).Len() != 0 {
		t.Fatal("reserved ledger admitted an edit", refusal, err)
	}
	if _, err := h.ledger.releaseRecovery(ctx, releaseRecoveryCommand{}); err != nil {
		t.Fatal(err)
	}
	state := LedgerFixtureOf(h.ledger).State()
	if state.Reserved || state.Frozen || disposition(t, h, false) != ledger.SettledLedger {
		t.Fatal("release froze or kept the ledger", *state)
	}
	if refusal, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", &record{pending: true}); err != nil || admission == nil || refusal != ledger.Admitted {
		t.Fatal("released ledger refused an edit", refusal, err)
	}
}
