package reservation

import "testing"

func TestASettledHoldTakesTheReservationAndTheSlot(t *testing.T) {
	s, w := open(t)
	release, ok := s.HoldSettled(t.Context())
	if !ok || !w.claimed || !s.Changing() {
		t.Fatal(ok, w.claimed)
	}
	release()
	if w.claimed || s.Changing() {
		t.Fatal("held after its release")
	}
	w.pending = true
	if release, ok := s.HoldSettled(t.Context()); ok || release != nil || s.Changing() {
		t.Fatal("held over an unfinished stop")
	}
}
