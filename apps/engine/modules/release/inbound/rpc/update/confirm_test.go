package update

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// Only the version that the owner was asked about is confirmed.
func TestAConfirmedRestartNamesItsVersion(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		f.retained()
		restart := f.command("restart")
		f.answer(rules.Publish, doneBody)
		f.answer(rules.Apply, map[string]any{"result": "blocked", "code": "UPDATE_BROWSER_STATE_UNKNOWN"})
		f.answer(rules.Publish, doneBody)
		is(t, result(t, restart), "ok", "")
		other := f.start("release.update.confirm", deadlined(map[string]any{"version": "3.0.0"}))
		is(t, result(t, other), "ok", "")
		if effect := f.poll(); effect != nil {
			t.Fatalf("another version was confirmed: %+v", effect)
		}
		confirm := f.start("release.update.confirm", deadlined(map[string]any{"version": "2.0.0"}))
		f.answer(rules.Publish, doneBody)
		if again := f.answer(rules.Apply, map[string]any{"result": "blocked", "code": "UPDATE_WORK_PENDING"}); value(again.ConfirmedVersion) != "2.0.0" {
			t.Fatalf("confirmed %+v", again)
		}
		f.answer(rules.Publish, doneBody)
		is(t, result(t, confirm), "ok", "")
	})
}
