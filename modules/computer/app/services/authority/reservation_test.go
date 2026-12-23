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
	start.Release()
	agent := hold(AgentAdmission)
	if agent.Release == nil {
		t.Fatal("a released reservation was refused")
	}
	// A release of the earlier hold releases nothing of the later one.
	start.Release()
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
		got.Release()
	}
}
