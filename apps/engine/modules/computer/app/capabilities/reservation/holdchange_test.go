package reservation

import "testing"

func TestAChangeThatStopsNothingTakesTheReservationAlone(t *testing.T) {
	s, w := open(t)
	release, ok := s.HoldChange(t.Context())
	if !ok || w.claimed || !s.Changing() {
		t.Fatal(ok, w.claimed)
	}
	if again, ok := s.HoldChange(t.Context()); ok || again != nil {
		t.Fatal("it was given twice")
	}
	release()
	if s.Changing() {
		t.Fatal("held after its release")
	}
}
