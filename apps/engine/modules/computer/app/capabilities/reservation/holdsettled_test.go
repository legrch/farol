package reservation

import "testing"

func TestASettledHoldTakesTheReservationAndTheSlot(t *testing.T) {
	s, w := open(t)
	release := s.HoldSettled(t.Context())
	if release == nil || !w.claimed || !s.Changing() {
		t.Fatal(w.claimed)
	}
	release()
	if w.claimed || s.Changing() {
		t.Fatal("held after its release")
	}
	w.pending = true
	if release := s.HoldSettled(t.Context()); release != nil || s.Changing() {
		t.Fatal("held over an unfinished stop")
	}
}
