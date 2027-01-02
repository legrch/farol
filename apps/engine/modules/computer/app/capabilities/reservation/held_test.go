package reservation

import (
	"context"
	"testing"
)

func TestTheReservationIsAskedWithoutBeingTaken(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	taken := func() bool { return s.Held(ctx) }
	if taken() {
		t.Fatal("a fresh owner holds nothing")
	}
	held := s.HoldStart(ctx)
	if held == nil || !taken() || !taken() {
		t.Fatal("a hold is not seen, or asking freed it")
	}
	held()
	if taken() {
		t.Fatal("the released reservation is still seen held")
	}
}
