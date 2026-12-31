package settings

import "testing"

// A command that is refused before it reaches the settings counts over a lost
// writer alone.
func TestAMissedCommandIsHeldOverALostWriterAlone(t *testing.T) {
	for _, lost := range []bool{false, true} {
		s, _ := open(t, verified(t))
		if lost {
			s.lose()
		}
		s.Miss(asOwner(t.Context()))
		if shown := s.Snapshot(t.Context()); shown.Withheld != lost {
			t.Fatal(lost, shown.Withheld)
		}
	}
}
