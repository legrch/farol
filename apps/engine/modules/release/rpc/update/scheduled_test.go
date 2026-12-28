package update

import (
	"testing"
)

// The tick looks as a check does.
func TestTheTickOfTheTimerFindsABuild(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		looked := f.perform(f.command("scheduled"), map[string]map[string]any{"discover": offering})
		is(t, looked, "ok", "")
		if string(looked.Data) != `{}` {
			t.Fatal(string(looked.Data))
		}
		if view := f.state().View; view.Phase != "available" || value(view.Version) != "2.0.0" {
			t.Fatalf("%+v", view)
		}
	})
}
