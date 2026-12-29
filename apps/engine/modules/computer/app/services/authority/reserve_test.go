package authority

import (
	"context"
	"testing"
)

func TestTheKeyChangeHoldsTheAuthorityAndTheSlot(t *testing.T) {
	s, w := open(t)
	ctx := context.Background()
	reserved, err := s.Reserve(ctx, ReserveCommand{})
	if err != nil || reserved.Status != Done || reserved.Release == nil || !w.claimed {
		t.Fatal(reserved, err)
	}
	if other := change(t, s, w, rename); other.Status != Refused || other.Code != codeTransition || other.HeldBy != AuthorityChange {
		t.Fatal("a change beside the key change", other.Status, other.Code)
	}
	if again, _ := s.Reserve(ctx, ReserveCommand{}); again.Release != nil || again.Code != codeTransition {
		t.Fatal("two key changes", again.Code)
	}
	reserved.Release()
	if w.claimed {
		t.Fatal("the slot is kept")
	}
	// Also where the journal can no longer be read.
	for _, unread := range []bool{false, true} {
		w.pending, w.failures["status"] = true, unread
		if refused, _ := s.Reserve(ctx, ReserveCommand{}); refused.Release != nil || refused.Code != codeStopUnfinished || w.claimed {
			t.Fatal("over an unfinished stop", refused.Code)
		}
	}
	w.pending = false
	if refused, _ := s.Reserve(ctx, ReserveCommand{}); refused.Release != nil || refused.Code != codeTransition || w.claimed {
		t.Fatal("over a journal that cannot be read", refused.Code)
	}
	w.failures["status"] = false
	w.busy = true
	if refused, _ := s.Reserve(ctx, ReserveCommand{}); refused.Release != nil || refused.Code != codeRunning {
		t.Fatal("beside a connector task", refused.Code)
	}
	w.busy = false
	if free, _ := s.Reserve(ctx, ReserveCommand{}); free.Release == nil {
		t.Fatal("a refused key change kept the authority", free.Code)
	}
}

// A panic of a port leaves neither the authority nor the slot held, on the way
// to the reservation, at its release, and where the release of the slot panics.
func TestAPanicFreesTheReservation(t *testing.T) {
	panics := func(run func()) {
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		run()
	}
	for _, point := range []string{"status", "read", "freed"} {
		s, w := open(t)
		w.on[point] = func() { panic(point) }
		panics(func() {
			reserved, _ := s.Reserve(context.Background(), ReserveCommand{})
			reserved.Release()
		})
		if point == "read" {
			panics(func() { _, _ = s.ReservePublication(context.Background(), ReservePublicationCommand{}) })
		}
		if held, _ := s.Hold(context.Background(), HoldCommand{Holder: ConnectorStart}); held.Release == nil {
			t.Error(point, "the authority is kept")
		}
		if point != "freed" && w.claimed {
			t.Error(point, "the slot is kept")
		}
	}
}
