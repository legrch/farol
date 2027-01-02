package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestCleanRetirementRetainsExactWitnessAndKnownRevision(t *testing.T) {
	s, j, _ := retiringOwner(t)
	h := admit(t, s, "1")
	b := running(t, s, h)
	if err := freezeOn(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := finishOn(s, context.Background(), h, b, turn.Result{
		ID:      "result",
		Outcome: turn.Failed,
		Code:    "FAILED",
	}, []byte("fixture answer")); err != nil {
		t.Fatal(err)
	}
	applyOK(t, s, h, acknowledge("result"))
	ackRev := s.revision
	evidence := turn.QuiescenceEvidence{
		Binding:   b,
		ResultID:  "result",
		Sequence:  93,
		Confirmed: true,
	}
	applyOK(t, s, h, settle(evidence))
	settleRev := s.revision
	applyOK(t, s, h, release(b.Reservation))
	releaseRev := s.revision
	// Duplicate ACK/event does not erase the original release prerequisites.
	applyOK(t, s, h, acknowledge("result"))
	later := evidence
	later.Sequence++
	applyOK(t, s, h, settle(later))
	oldRev := s.revision
	proof, err := retired(s, context.Background())
	if err != nil || proof == nil || j.retireCalls != 1 {
		t.Fatal(proof, err)
	}
	r := receiptOf(t, proof)
	if r.Write.PreviousRevision != oldRev || r.Write.Revision != oldRev+1 || r.Write.Root != s.root || len(r.Write.Turns) != 1 {
		t.Fatal("wrong owner/revision", r)
	}
	got := r.Write.Turns[0]
	if got.Quiescence != evidence || got.AcknowledgedRevision != ackRev || got.SettledRevision != settleRev || got.ReleasedRevision != releaseRev {
		t.Fatal("synthesized or erased actual witness", got)
	}
	expectCurrent(t, h, false)
	if _, err := admitOn(s, context.Background(), route("2"), intentDigest); !errors.Is(err, domain.ErrLifecycleFrozen) {
		t.Fatal("retired admission", err)
	}
	if _, err := retired(s, context.Background()); !errors.Is(err, domain.ErrLifecycleFrozen) || j.retireCalls != 1 {
		t.Fatal("retirement replay", err)
	}
	r.Write.Turns[0].Binding.TaskEpoch++
	if receiptOf(t, proof).Write.Turns[0].Binding != h.fixed {
		t.Fatal("proof aliased callback copy")
	}
}
