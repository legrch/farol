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
	if second := hold(AuthorityChange); second.Release != nil || second.HeldBy != ConnectorStart {
		t.Fatal("two holders", second.HeldBy)
	}
	start.Release()
	change := hold(AuthorityChange)
	if change.Release == nil {
		t.Fatal("a released reservation was refused")
	}
	// A release of the earlier hold releases nothing of the later one.
	start.Release()
	if third := hold(ConnectorStart); third.Release != nil || third.HeldBy != AuthorityChange {
		t.Fatal("a stale release freed the reservation", third.HeldBy)
	}
}

func TestAHoldNeedsAKnownHolder(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	for _, holder := range []Holder{"", "someone", "agent-admission"} {
		got, err := s.Hold(ctx, HoldCommand{Holder: holder})
		if got.Release != nil || err == nil {
			t.Fatal("held for", holder, err)
		}
	}
	for _, holder := range []Holder{AuthorityChange, ConnectorStart} {
		got, err := s.Hold(ctx, HoldCommand{Holder: holder})
		if got.Release == nil || err != nil {
			t.Fatal("refused for", holder, err)
		}
		got.Release()
	}
}

func TestAStartHoldsTheOneReservation(t *testing.T) {
	ctx := context.Background()
	owner := New(Dependencies{})
	reservation := Reservation{Authority: owner}
	if reservation.Held(ctx) || reservation.Stands(ctx) {
		t.Fatal("a fresh owner holds nothing")
	}
	release, ok := reservation.HoldStart(ctx)
	if !ok || !reservation.Held(ctx) || !reservation.Stands(ctx) {
		t.Fatal("a start did not take a free reservation")
	}
	other, err := owner.Hold(ctx, HoldCommand{Holder: AuthorityChange})
	if err != nil || other.Release != nil || other.HeldBy != ConnectorStart {
		t.Fatal(other, err)
	}
	if again, ok := reservation.HoldStart(ctx); ok || again != nil {
		t.Fatal("it was given twice")
	}
	release()
	if reservation.Held(ctx) || reservation.Stands(ctx) {
		t.Fatal("the released reservation is still held")
	}
	// Held by another, a start is refused, and its old release frees nothing.
	change, err := owner.Hold(ctx, HoldCommand{Holder: AuthorityChange})
	if err != nil || change.Release == nil {
		t.Fatal(change, err)
	}
	if again, ok := reservation.HoldStart(ctx); ok || again != nil {
		t.Fatal("a second holder was let in")
	}
	release()
	if !reservation.Held(ctx) {
		t.Fatal("a stale release freed another's hold")
	}
}
