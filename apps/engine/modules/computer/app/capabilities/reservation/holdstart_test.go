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
	release := reservation.HoldStart(ctx)
	if release == nil || !reservation.Held(ctx) || !reservation.Stands(ctx) {
		t.Fatal("a start did not take a free reservation")
	}
	other := reservation.Take(capabilityport.TakeParams{Holder: capabilityport.HolderChange})
	if other.Release != nil || other.Held.HeldBy != capabilityport.HolderStart {
		t.Fatal(other)
	}
	if again := reservation.HoldStart(ctx); again != nil {
		t.Fatal("it was given twice")
	}
	release()
	if reservation.Held(ctx) || reservation.Stands(ctx) {
		t.Fatal("the released reservation is still held")
	}
	// Held by another, a start is refused, and its old release frees nothing.
	change := reservation.Take(capabilityport.TakeParams{Holder: capabilityport.HolderChange}).Release
	if change == nil {
		t.Fatal("change refused")
	}
	if again := reservation.HoldStart(ctx); again != nil {
		t.Fatal("a second holder was let in")
	}
	release()
	if !reservation.Held(ctx) {
		t.Fatal("a stale release freed another's hold")
	}
}
