package turn

import (
	"errors"
	"testing"
)

func TestKnownResultSurvivesLostDeliveryAndUnknownIsSticky(t *testing.T) {
	turn, b := running(t)
	turn, err := turn.Delta(b, 1)
	if err != nil {
		t.Fatal(err)
	}
	result := Result{ID: "result-a", Outcome: Completed, Code: "COMPLETED"}
	turn, err = turn.Finish(b, result)
	if err != nil {
		t.Fatal(err)
	}
	if turn.phase != ResultReady || turn.acknowledged || turn.Reusable() {
		t.Fatal("completion forged delivery")
	}
	same, err := turn.Finish(b, result)
	if err != nil || same != turn {
		t.Fatal("retained result replay is not idempotent")
	}
	if _, err := turn.Acknowledge(identity("b"), result.ID); !errors.Is(err, Correlation) {
		t.Fatal(err)
	}
	if _, err := turn.Acknowledge(turn.identity(), "foreign"); !errors.Is(err, Correlation) {
		t.Fatal(err)
	}
	if _, err := turn.Finish(b, Result{ID: "different", Outcome: Completed, Code: "COMPLETED"}); !errors.Is(err, Conflict) {
		t.Fatal(err)
	}
	unknown, b := running(t)
	unknown, err = unknown.Finish(b, Result{ID: "unknown-a", Outcome: UnknownOutcome, Code: "SEND_REPLY_LOST"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unknown.Settle(QuiescenceEvidence{Binding: b, ResultID: "unknown-a", Sequence: 1, Confirmed: true}); !errors.Is(err, Unsettled) {
		t.Fatal(err)
	}
	if _, err := unknown.Finish(b, result); !errors.Is(err, Conflict) {
		t.Fatal(err)
	}
	if _, err := unknown.Delta(b, 1); !errors.Is(err, Transition) {
		t.Fatal(err)
	}
	if _, err := unknown.Dispatch(b); !errors.Is(err, Transition) {
		t.Fatal(err)
	}
}
