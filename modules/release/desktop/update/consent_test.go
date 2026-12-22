package update

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	rules "github.com/legrch/farol/modules/release/domain/update"
)

// A write answers what was written, which may be no confirmation.
func TestAPreferenceCommandAnswersWhatWasWritten(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported("writeAutomatic", "writeOnQuit"))
		automatic := f.start("release.update.automatic", deadlined(map[string]any{"enabled": true, "scope": "download-and-install"}))
		if effect := f.answer(rules.WriteAutomatic, map[string]any{
			"result": "confirmed", "enabled": true, "scope": "download-and-install",
		}); effect.Enabled == nil || !*effect.Enabled || value(effect.Scope) != "download-and-install" {
			t.Fatalf("%+v", effect)
		}
		got := decode[wire.ReleaseUpdatePreference](t, f.perform(automatic, nil))
		if got.Status != "confirmed" || !got.Enabled || value(got.Scope) != "download-and-install" || got.Code != nil {
			t.Fatalf("%+v", got)
		}
		refusedWrite := f.start("release.update.onquit", deadlined(map[string]any{"enabled": true}))
		f.answer(rules.WriteQuitPreference, map[string]any{"result": "refused", "code": "UPDATE_WRITE_REFUSED"})
		got = decode[wire.ReleaseUpdatePreference](t, f.perform(refusedWrite, nil))
		if got.Status != "refused" || value(got.Code) != "UPDATE_WRITE_REFUSED" {
			t.Fatalf("%+v", got)
		}
	})
}
