package update

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestAReadyPackageAndItsHandOffsRoundTrip(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported("prepareLocal", "applyOnQuit", "writeOnQuit"))
		f.retained()
		restart := f.command("restart")
		f.answer(rules.Publish, doneBody)
		apply := f.answer(rules.Apply, map[string]any{"result": "blocked", "code": "UPDATE_BROWSER_STATE_UNKNOWN"})
		if apply.Package == nil || apply.Package.Handle != "stage-a" || apply.Package.BuildId != buildA || apply.ConfirmedVersion != nil {
			t.Fatalf("apply %+v", apply)
		}
		f.answer(rules.Publish, doneBody)
		is(t, result(t, restart), "ok", "")
		confirm := f.start("release.update.confirm", deadlined(map[string]any{"version": "2.0.0"}))
		f.answer(rules.Publish, doneBody)
		if again := f.answer(rules.Apply, map[string]any{"result": "blocked", "code": "UPDATE_WORK_PENDING"}); value(again.ConfirmedVersion) != "2.0.0" {
			t.Fatalf("confirmed %+v", again)
		}
		f.answer(rules.Publish, doneBody)
		is(t, result(t, confirm), "ok", "")

		replace := f.start("release.update.prepare", deadlined(map[string]any{"expectedBuildId": buildA}))
		is(t, result(t, replace), "ok", "")
		if f.poll() != nil {
			t.Fatal("a blocked package was replaced")
		}
		check := f.command("check")
		f.answer(rules.Publish, doneBody)
		is(t, result(t, check), "ok", "")
		prepare := f.start("release.update.prepare", deadlined(map[string]any{"expectedBuildId": buildA}))
		f.answer(rules.Publish, doneBody)
		f.answer(rules.Import, map[string]any{"result": "refused", "code": "UPDATE_LOCAL_MANIFEST_INVALID", "recovery": "not-required"})
		f.answer(rules.Publish, doneBody)
		is(t, result(t, prepare), "ok", "")
		if view := f.state().View; view.Phase != "ready" || value(view.BlockedBy) != "UPDATE_LOCAL_MANIFEST_INVALID" {
			t.Fatalf("view %+v", view)
		}
	})
}
