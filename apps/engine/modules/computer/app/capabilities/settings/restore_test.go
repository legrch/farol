package settings

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// A command of the owner is refused while the authority is held, so the file and
// the volume are asked before it is taken, and the file again under it.
func TestTheFileAndTheVolumeAreAskedBeforeTheAuthorityIsTaken(t *testing.T) {
	s, w := open(t, verified(t))
	unreadBack(t, s, w, 1)
	var asked []string
	var note func(string)
	note = func(point string) {
		w.on[point] = func() {
			asked = append(asked, point)
			note(point)
		}
	}
	w.on = map[string]func(){}
	note("load")
	note("room")
	s.deps.Reservation = booking{settled: func(context.Context) func() {
		asked = append(asked, "hold")
		return func() { asked = append(asked, "release") }
	}}
	if got := s.Restore(t.Context()); got.Status != Done {
		t.Fatal(got)
	}
	if !slices.Equal(asked, []string{"load", "room", "hold", "load", "release"}) {
		t.Fatal(asked)
	}
}

// held is an owed approval whose next reading of the file does not end until it
// is let go.
func held(t *testing.T) (s *Capability, w *world, reading, let chan struct{}) {
	t.Helper()
	s, w = open(t, verified(t))
	unreadBack(t, s, w, 1)
	reading, let = make(chan struct{}), make(chan struct{})
	w.on = map[string]func(){"load": func() {
		close(reading)
		<-let
	}}
	return s, w, reading, let
}

func inherit(t *testing.T, s *Capability, changes []settings.Change, unknown bool) {
	t.Helper()
	s.Withhold(t.Context(), changes, unknown)
}
