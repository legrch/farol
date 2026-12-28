package update

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestAWholeUpdateRoundTripsThroughTheWire(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(every())
		check := f.command("check")
		f.answer(rules.Publish, doneBody)
		f.answer(rules.Discover, offering)
		f.answer(rules.ResolveFailure, doneBody)
		if effect := f.answer(rules.DescribeNotice, map[string]any{
			"result": "notice", "notice": map[string]any{"key": "offer", "seen": false},
		}); effect.View == nil || value(effect.Version) != "2.0.0" || effect.Reuse == nil {
			t.Fatalf("notice %+v", effect)
		}
		f.answer(rules.Publish, doneBody)
		is(t, result(t, check), "ok", "")

		seen := f.start("release.update.acknowledge", deadlined(map[string]any{"key": "offer"}))
		if effect := f.answer(rules.MarkSeen, doneBody); value(effect.Key) != "offer" {
			t.Fatalf("seen %+v", effect)
		}
		f.take(rules.Publish)
		is(t, result(t, seen), "ok", "")

		later := f.command("later")
		if effect := f.answer(rules.DeferBuild, doneBody); value(effect.BuildId) != buildA {
			t.Fatalf("defer %+v", effect)
		}
		f.answer(rules.ResolveFailure, doneBody)
		f.answer(rules.DescribeNotice, lostBody)
		f.answer(rules.Publish, doneBody)
		is(t, result(t, later), "ok", "")
		if view := f.state().View; view.Phase != "available" || view.Deferred == nil || !*view.Deferred || view.Notice == nil {
			t.Fatalf("view %+v", view)
		}
	})
}
