package update

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// What was put off stays on offer.
func TestABuildIsPutOff(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		f.offered()
		later := f.command("later")
		if effect := f.answer(rules.DeferBuild, doneBody); value(effect.BuildId) != buildA {
			t.Fatalf("defer %+v", effect)
		}
		f.answer(rules.Publish, doneBody)
		is(t, result(t, later), "ok", "")
		if view := f.state().View; view.Phase != "available" || view.Deferred == nil || !*view.Deferred {
			t.Fatalf("%+v", view)
		}
	})
}
