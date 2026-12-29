package settings

import (
	"context"
	"slices"
	"testing"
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
	s.deps.Hold = func(context.Context) (func(), bool) {
		asked = append(asked, "hold")
		return func() { asked = append(asked, "release") }, true
	}
	if got, err := s.Restore(t.Context(), RestoreCommand{}); err != nil || got.Status != Done {
		t.Fatal(got, err)
	}
	if !slices.Equal(asked, []string{"load", "room", "hold", "load", "release"}) {
		t.Fatal(asked)
	}
}

// held is an owed approval whose next reading of the file does not end until it
// is let go.
func held(t *testing.T) (s *Service, w *world, reading, let chan struct{}) {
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

func inherit(t *testing.T, s *Service, command WithholdCommand) {
	t.Helper()
	if _, err := s.Withhold(t.Context(), command); err != nil {
		t.Fatal(err)
	}
}
