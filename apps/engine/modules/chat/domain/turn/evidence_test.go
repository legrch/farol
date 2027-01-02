package turn

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestQuiescenceMustFollowLatestOutputAndNameExactResult(t *testing.T) {
	turn, b := running(t)
	turn, err := turn.Delta(b, 9)
	if err != nil {
		t.Fatal(err)
	}
	turn, err = turn.Finish(b, Result{
		ID:      "result-a",
		Outcome: Completed,
		Code:    "COMPLETED",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, sequence := range []uint64{0, 8, 9} {
		changed, err := turn.Settle(QuiescenceEvidence{
			Binding:   b,
			ResultID:  "result-a",
			Sequence:  sequence,
			Confirmed: true,
		})
		if !errors.Is(err, domain.ErrTurnSequence) || changed != turn {
			t.Fatal("stale quiescence changed result lifecycle", err)
		}
	}
	changed, err := turn.Settle(QuiescenceEvidence{
		Binding:   b,
		ResultID:  "foreign-result",
		Sequence:  10,
		Confirmed: true,
	})
	if !errors.Is(err, domain.ErrTurnCorrelation) || changed != turn {
		t.Fatal("foreign result settled lifecycle", err)
	}
	changed, err = turn.Settle(QuiescenceEvidence{
		Binding:  b,
		ResultID: "result-a",
		Sequence: 10,
	})
	if !errors.Is(err, domain.ErrTurnUnsettled) || changed != turn {
		t.Fatal("unconfirmed observation settled lifecycle", err)
	}
	settled, err := turn.Settle(QuiescenceEvidence{
		Binding:   b,
		ResultID:  "result-a",
		Sequence:  10,
		Confirmed: true,
	})
	if err != nil || !settled.settled || settled.Reusable() {
		t.Fatal("quiescence was not independent of delivery ACK", err)
	}
}
