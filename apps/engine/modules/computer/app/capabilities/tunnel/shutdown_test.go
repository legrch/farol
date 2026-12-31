package tunnel

import (
	"slices"
	"testing"
)

// The calls that wait for the client are stopped between the mark and its end.
func TestShutdownStopsTheCallsBetweenTheMarkAndTheEnd(t *testing.T) {
	s := serve(t)
	s.owned()
	stopped := false
	if err := s.Shutdown(func() { stopped = s.Shut() && len(s.owner.said()) == 0 }); err != nil || !stopped || !slices.Equal(s.owner.said(), []string{"shutdown"}) {
		t.Fatal(err, stopped, s.owner.said())
	}
}
