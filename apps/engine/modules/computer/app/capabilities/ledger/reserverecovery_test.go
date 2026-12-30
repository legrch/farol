package ledger

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// R11, reservation first: an edit admitted after a reservation is refused
// with nothing recorded or claimed.
func TestRecoveryReservationBeforeAdmission(t *testing.T) {
	h := newHarness(t)
	if !reserve(t, h) {
		t.Fatal("reservation refused")
	}
	refusal, admission, err := h.ledger.admitSettingsEdit(context.Background(), "op", &record{pending: true})
	if err != nil || refusal != ledger.Reserved || admission != nil || len(LedgerFixtureOf(h.ledger).Records()) != 0 || claim.FixtureOf(h.claims).Len() != 0 {
		t.Fatal(refusal, err)
	}
}
