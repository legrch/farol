package reservation

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestAStartHoldsTheOneReservation(t *testing.T) {
	ctx := context.Background()
	owner := New(Deps{})
	reservation := owner
	if reservation.Held(ctx) || reservation.Stands(ctx) {
		t.Fatal("a fresh owner holds nothing")
	}
	release, ok := reservation.HoldStart(ctx)
	if !ok || !reservation.Held(ctx) || !reservation.Stands(ctx) {
		t.Fatal("a start did not take a free reservation")
	}
	free, other := reservation.Take(capabilityport.HolderChange, "")
	if free != nil || other.HeldBy != capabilityport.HolderStart {
		t.Fatal(other)
	}
	if again, ok := reservation.HoldStart(ctx); ok || again != nil {
		t.Fatal("it was given twice")
	}
	release()
	if reservation.Held(ctx) || reservation.Stands(ctx) {
		t.Fatal("the released reservation is still held")
	}
	// Held by another, a start is refused, and its old release frees nothing.
	change, _ := reservation.Take(capabilityport.HolderChange, "")
	if change == nil {
		t.Fatal("change refused")
	}
	if again, ok := reservation.HoldStart(ctx); ok || again != nil {
		t.Fatal("a second holder was let in")
	}
	release()
	if !reservation.Held(ctx) {
		t.Fatal("a stale release freed another's hold")
	}
}
