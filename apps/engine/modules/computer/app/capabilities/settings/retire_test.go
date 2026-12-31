package settings

import "testing"

// A retired owner says nothing more to the desktop that waited for it.
func TestARetiredOwnerEndsItsOwnWorkAndItsWaiting(t *testing.T) {
	s, _ := open(t, verified(t))
	_, changed, err := s.Observe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Retire(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	default:
		t.Fatal("still waited for")
	}
	if !s.stopped {
		t.Fatal("its own work goes on")
	}
}
