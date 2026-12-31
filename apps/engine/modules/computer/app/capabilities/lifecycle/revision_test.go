//go:build darwin || linux

package lifecycle

import "testing"

func TestTheRevisionIsTheLifetimeAndItsNewestStop(t *testing.T) {
	s, _, _ := fixture(t)
	for stops := range 2 {
		now, err := s.Revision(ctx)
		if err != nil || now != current(s) || now.Stop != stops {
			t.Fatal(now, err)
		}
		stop(t, s)
	}
}
