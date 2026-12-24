package start

import (
	"context"
	"testing"

	authority "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
)

func TestAStartHoldsTheOneReservation(t *testing.T) {
	ctx := context.Background()
	owner := authority.New(authority.Dependencies{})
	reservation := Reservation{Authority: owner}
	if reservation.Held(ctx) {
		t.Fatal("a fresh owner holds nothing")
	}
	release, ok := reservation.HoldStart(ctx)
	if !ok || !reservation.Held(ctx) {
		t.Fatal("a start did not take a free reservation")
	}
	other, err := owner.Hold(ctx, authority.HoldCommand{Holder: authority.AuthorityChange})
	if err != nil || other.Release != nil || other.HeldBy != authority.ConnectorStart {
		t.Fatal(other, err)
	}
	release()
	if reservation.Held(ctx) {
		t.Fatal("the released reservation is still held")
	}
	// Held by another, a start is refused, and its old release frees nothing.
	change, err := owner.Hold(ctx, authority.HoldCommand{Holder: authority.AuthorityChange})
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
