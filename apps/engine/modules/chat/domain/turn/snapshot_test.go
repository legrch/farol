package turn

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestLiveAgreesWithThePhaseAndItsResult(t *testing.T) {
	for _, c := range []struct {
		snapshot Snapshot
		live     bool
		err      error
	}{
		{Snapshot{Phase: Admitted}, true, nil},
		{Snapshot{Phase: Pending}, true, nil},
		{Snapshot{Phase: Running}, true, nil},
		{Snapshot{Phase: AwaitingOwner}, true, nil},
		{Snapshot{
			Phase:     ResultReady,
			HasResult: true,
		}, false, nil},
		{Snapshot{
			Phase:     Delivered,
			HasResult: true,
		}, false, nil},
		{Snapshot{
			Phase:     Cancelled,
			HasResult: true,
		}, false, nil},
		{Snapshot{Phase: Unknown}, false, domain.ErrTurnUnsettled},
		{Snapshot{
			Phase:     Running,
			HasResult: true,
			Result:    Result{Outcome: UnknownOutcome},
		}, false, domain.ErrTurnUnsettled},
		{Snapshot{
			Phase:     Running,
			HasResult: true,
		}, false, domain.ErrTurnInvalid},
		{Snapshot{Phase: Delivered}, false, domain.ErrTurnInvalid},
		{Snapshot{Phase: "provider-ready"}, false, domain.ErrTurnInvalid},
	} {
		if live, err := c.snapshot.Live(); live != c.live || err != c.err {
			t.Fatal(c.snapshot.Phase, c.snapshot.HasResult, live, err)
		}
	}
}

func TestOnlyAnUntouchedAdmissionIsBare(t *testing.T) {
	if !(Snapshot{Phase: Admitted}).Bare() {
		t.Fatal("untouched admission")
	}
	for _, moved := range []Snapshot{{Phase: Pending}, {
		Phase:    Admitted,
		Reserved: true,
	}, {
		Phase: Admitted,
		Bound: true,
	}, {
		Phase:      Admitted,
		SendIntent: true,
	}, {
		Phase:     Admitted,
		HasResult: true,
	}, {
		Phase:             Admitted,
		OutstandingCallID: "call",
	}} {
		if moved.Bare() {
			t.Fatalf("bare after it moved: %+v", moved)
		}
	}
}

func TestOnlyACompletedDeliveredAndSettledTurnIsFollowable(t *testing.T) {
	done := Snapshot{
		HasResult:            true,
		Result:               Result{Outcome: Completed},
		DeliveryAcknowledged: true,
		LifecycleSettled:     true,
	}
	if !done.Followable() {
		t.Fatal("completed turn")
	}
	for name, change := range map[string]func(*Snapshot){
		"no result":      func(s *Snapshot) { s.HasResult = false },
		"refused":        func(s *Snapshot) { s.Result.Outcome = Refused },
		"unknown":        func(s *Snapshot) { s.Result.Outcome = UnknownOutcome },
		"unacknowledged": func(s *Snapshot) { s.DeliveryAcknowledged = false },
		"unsettled":      func(s *Snapshot) { s.LifecycleSettled = false },
		"open call":      func(s *Snapshot) { s.OutstandingCallID = "call" },
	} {
		s := done
		change(&s)
		if s.Followable() {
			t.Error(name)
		}
	}
}

// Only a turn whose message is known not to have left says so of its end.
func TestATurnThatEndedWithoutItsMessageIsUnsent(t *testing.T) {
	queued, err := New(identity("a"), digest)
	if err != nil {
		t.Fatal(err)
	}
	if queued.Snapshot().Unsent() {
		t.Fatal("a turn that goes on has ended")
	}
	if cancelled, err := queued.Cancel("result"); err != nil || !cancelled.Snapshot().Unsent() {
		t.Fatal(cancelled, err)
	}
	for code, unsent := range map[string]bool{
		NotSent: true,
		"CODE":  false,
	} {
		asked, b := prepared(t)
		asked, err := asked.Dispatch(b)
		if err != nil {
			t.Fatal(err)
		}
		ended, err := asked.Finish(b, Result{
			ID:      "result",
			Outcome: Failed,
			Code:    code,
		})
		if err != nil || ended.Snapshot().Unsent() != unsent {
			t.Fatal(code, err)
		}
	}
	// What the provider accepted was sent, whatever the result says.
	for _, outcome := range []Outcome{Completed, Refused, UnknownOutcome, Failed} {
		sent, b := running(t)
		sent, err := sent.Delta(b, 1)
		if err != nil {
			t.Fatal(err)
		}
		ended, err := sent.Finish(b, Result{
			ID:      "result",
			Outcome: outcome,
			Code:    NotSent,
		})
		if err != nil || ended.Snapshot().Unsent() {
			t.Fatal(outcome, err)
		}
	}
}

func TestMetadataHasNoContent(t *testing.T) {
	turn, _ := prepared(t)
	encoded, err := json.Marshal(turn.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	for _, secretField := range []string{"prompt", "answer", "cookie", "token", "digest"} {
		if strings.Contains(strings.ToLower(string(encoded)), secretField) {
			t.Fatalf("projection exposes %s", secretField)
		}
	}
}
