package reservation

import "testing"

func TestDesktopReadsReservationAtCallTime(t *testing.T) {
	// Composition holds the pointer and sets it later.
	var r *Capability
	changing := func() bool { return r.Changing() }
	if !changing() {
		t.Fatal("unwired reservation accepted a change")
	}
	r, _ = open(t)
	if changing() {
		t.Fatal("free reservation blocked the desktop")
	}
	release := r.HoldStart(t.Context())
	if release == nil {
		t.Fatal("refused start")
	}
	defer release()
	if !changing() {
		t.Fatal("lost start reservation")
	}
}
