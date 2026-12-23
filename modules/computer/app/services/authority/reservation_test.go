package authority

import (
	"context"
	"testing"
)

func TestOneHolderAtATimeAndASecondIsRefusedAtOnce(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	hold := func(holder Holder) *HoldResult {
		t.Helper()
		result, err := s.Hold(ctx, HoldCommand{Holder: holder})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	start := hold(ConnectorStart)
	if start.Release == nil {
		t.Fatal("a free reservation was refused")
	}
	// Nothing waits: this returns while the first still holds.
	if second := hold(AgentAdmission); second.Release != nil || second.HeldBy != ConnectorStart {
		t.Fatal("two holders", second.HeldBy)
	}
	start.Release(Released{})
	agent := hold(AgentAdmission)
	if agent.Release == nil {
		t.Fatal("a released reservation was refused")
	}
	// A release of the earlier hold releases nothing of the later one.
	start.Release(Released{})
	if third := hold(AuthorityChange); third.Release != nil || third.HeldBy != AgentAdmission {
		t.Fatal("a stale release freed the reservation", third.HeldBy)
	}
}

func TestAHoldNeedsAKnownHolder(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	for _, holder := range []Holder{"", "someone"} {
		got, err := s.Hold(ctx, HoldCommand{Holder: holder})
		if got.Release != nil || err == nil {
			t.Fatal("held for", holder, err)
		}
	}
	for _, holder := range []Holder{AuthorityChange, ConnectorStart, AgentAdmission} {
		got, err := s.Hold(ctx, HoldCommand{Holder: holder})
		if got.Release == nil || err != nil {
			t.Fatal("refused for", holder, err)
		}
		got.Release(Released{})
	}
}

// An Agent admission ends with the Agent running or not, and no change can see
// the reservation free before that is recorded.
func TestTheReleaseOfAnAgentAdmissionRecordsTheAgent(t *testing.T) {
	s, w := open(t)
	ctx := context.Background()
	admission, err := s.Hold(ctx, HoldCommand{Holder: AgentAdmission})
	if err != nil {
		t.Fatal(err)
	}
	w.on["agent recorded"] = func() {
		if s.current == 0 || len(s.mu) != 1 {
			t.Error("the reservation was free before the Agent was recorded")
		}
	}
	admission.Release(Released{AgentRunning: true})
	if got := change(t, s, w, rename); got.Status != Refused || got.Code != "CODEX_HOST_TASK_IN_PROGRESS" {
		t.Fatal("a change after the admission", got.Status, got.Code)
	}
	// A second release records nothing, and neither does a start's.
	admission.Release(Released{})
	start, err := s.Hold(ctx, HoldCommand{Holder: ConnectorStart})
	if err != nil {
		t.Fatal(err)
	}
	start.Release(Released{})
	if !w.agent || w.on["agent recorded"] != nil {
		t.Fatal("the Agent was forgotten")
	}
}

func TestTheReservationIsAskedWithoutBeingTaken(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	taken := func() bool {
		result, err := s.Taken(ctx, TakenQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return result.Taken
	}
	if taken() {
		t.Fatal("a fresh owner holds nothing")
	}
	held, err := s.Hold(ctx, HoldCommand{Holder: ConnectorStart})
	if err != nil || held.Release == nil || !taken() || !taken() {
		t.Fatal("a hold is not seen, or asking freed it", err)
	}
	held.Release(Released{})
	if taken() {
		t.Fatal("the released reservation is still seen held")
	}
}
