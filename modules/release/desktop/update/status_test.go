package update

import "testing"

func TestStatusShowsWhereTheLifetimeStands(t *testing.T) {
	bubble(t, func(f *fixture) {
		open := f.start("release.update.open", deadlined(map[string]any{"ports": ported()}))
		if state := f.state(); !state.Initializing || state.Lost || state.Pending != 1 || state.Quit.Status != "idle" {
			t.Fatalf("%+v", state)
		}
		f.answer("recover", nothing)
		result(t, open)
		if state := f.state(); state.Initializing || state.Pending != 0 || state.View.Phase != "idle" || !state.HandoffSafe {
			t.Fatalf("%+v", state)
		}
	})
}
