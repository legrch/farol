package authority

import "testing"

func TestDesktopReadsReservationAtCallTime(t *testing.T) {
	var r Reservation
	changing := r.Changing
	if !changing() {
		t.Fatal("unwired reservation accepted a change")
	}
	r.Authority, _ = open(t)
	if changing() || r.Busy() {
		t.Fatal("free reservation blocked the desktop")
	}
	release, ok := r.HoldStart(t.Context())
	if !ok {
		t.Fatal("refused start")
	}
	defer release()
	if !changing() || !r.Busy() {
		t.Fatal("lost start reservation")
	}
}
