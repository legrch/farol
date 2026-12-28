package update

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestASkipRoundTrips(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		f.offered()
		skip := f.command("skip")
		if effect := f.answer(rules.SkipBuild, doneBody); value(effect.BuildId) != buildA {
			t.Fatalf("skip %+v", effect)
		}
		f.answer(rules.Publish, doneBody)
		is(t, result(t, skip), "ok", "")
	})
}
