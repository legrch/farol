package reservation

import "testing"

func TestAChangeThatStopsNothingTakesTheReservationAlone(t *testing.T) {
	s, w := open(t)
	release := s.HoldChange(t.Context())
	if release == nil || w.claimed || !s.Changing() {
		t.Fatal(w.claimed)
	}
	if again := s.HoldChange(t.Context()); again != nil {
		t.Fatal("it was given twice")
	}
	release()
	if s.Changing() {
		t.Fatal("held after its release")
	}
}
