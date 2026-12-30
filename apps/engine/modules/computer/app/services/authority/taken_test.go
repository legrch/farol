package authority

import (
	"context"
	"testing"
)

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
	held, ok := (Reservation{Authority: s}).HoldStart(ctx)
	if !ok || held == nil || !taken() || !taken() {
		t.Fatal("a hold is not seen, or asking freed it")
	}
	held()
	if taken() {
		t.Fatal("the released reservation is still seen held")
	}
}
