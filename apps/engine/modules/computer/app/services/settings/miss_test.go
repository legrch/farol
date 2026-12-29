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
		if _, err := s.Miss(ByOwner(t.Context()), MissCommand{}); err != nil {
			t.Fatal(err)
		}
		if shown, err := s.Snapshot(t.Context(), SnapshotQuery{}); err != nil || shown.Withheld != lost {
			t.Fatal(lost, shown.Withheld, err)
		}
	}
}
