//go:build darwin || linux

package lifecycle

import "testing"

func TestOnlyAStopThatNobodyConfirmedIsUnconfirmed(t *testing.T) {
	s, _, _ := fixture(t)
	unconfirmed := func(want bool) {
		t.Helper()
		if got, err := s.HasUnconfirmedStop(ctx); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	unconfirmed(false)
	stop(t, s)
	unconfirmed(true)
	if err := confirm(s, 0); err != nil {
		t.Fatal(err)
	}
	unconfirmed(false)
}
