package update

import (
	"testing"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// A caller that gives up stops waiting and stops nothing: the effect is still
// handed out, answered and shown.
func TestAWaitingCommandThatIsGivenUpGoesOn(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported())
		check := f.start("release.update.check", map[string]any{"deadlineMillis": within(time.Second), "manual": true})
		f.answer(rules.Publish, doneBody)
		discover := f.take(rules.Discover)
		time.Sleep(time.Second)
		is(t, result(t, check), "unknown", "update_command_pending")
		// No caller waits any more; the view still tells.
		if state := f.state(); state.View.Phase != "checking" || state.Pending != 0 {
			t.Fatalf("%+v", state)
		}
		is(t, f.reply(discover, offering), "ok", "")
		f.answer(rules.Publish, doneBody)
		if state := f.state(); state.View.Phase != "available" || state.Pending != 0 {
			t.Fatalf("%+v", state)
		}
	})
}

const buildC = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"

func TestAPrepareReplacesOnlyTheNamedBuild(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported("prepareLocal"))
		f.retained()
		// Without the build, or with another, nothing is replaced.
		for _, body := range []map[string]any{deadlined(nil), deadlined(map[string]any{"expectedBuildId": digest})} {
			f.call("release.update.prepare", body)
			if effect := f.poll(); effect != nil {
				t.Fatalf("%+v", effect)
			}
		}
		prepare := f.start("release.update.prepare", deadlined(map[string]any{"expectedBuildId": buildA}))
		f.answer(rules.Publish, doneBody)
		newer := packageA()
		newer["handle"], newer["version"], newer["buildId"] = "stage-b", "2.0.1", digest
		newer["archiveSha256"], newer["artifactSha256"] = buildC, buildC
		f.answer(rules.Import, map[string]any{"result": "staged", "package": newer})
		f.answer(rules.Retain, doneBody)
		f.answer(rules.Publish, doneBody)
		is(t, result(t, prepare), "ok", "")
		if view := f.state().View; view.Phase != "ready" || value(view.Version) != "2.0.1" {
			t.Fatalf("%+v", view)
		}
	})
}
