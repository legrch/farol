package settings

import "testing"

func TestOnlyALostWriterWithholdsAfterAMiss(t *testing.T) {
	for _, lost := range []bool{false, true} {
		s, _ := open(t, verified(t))
		if lost {
			s.lose()
		}
		s.Miss(t.Context())
		if s.Withheld(t.Context()) != lost {
			t.Fatal(lost)
		}
	}
}
