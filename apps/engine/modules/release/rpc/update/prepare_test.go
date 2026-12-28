package update

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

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
