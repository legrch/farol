package operation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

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
