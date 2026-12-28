package update

import (
	"testing"
)

// The search of an owner who did not opt in brings nothing in.
func TestTheOwnersOwnSearchFindsABuild(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		looked := f.perform(f.command("manual"), map[string]map[string]any{"discover": offering})
		is(t, looked, "ok", "")
		if string(looked.Data) != `{}` {
			t.Fatal(string(looked.Data))
		}
		if view := f.state().View; view.Phase != "available" || value(view.Version) != "2.0.0" {
			t.Fatalf("%+v", view)
		}
	})
}
