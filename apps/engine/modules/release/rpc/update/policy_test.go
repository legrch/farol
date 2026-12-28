package update

import (
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// It answers what was written, which may be no confirmation.
func TestTheChoiceOfAutomaticUpdatesAnswersWhatWasWritten(t *testing.T) {
	bubble(t, func(f *fixture) {
		f.opened(ported("writeAutomatic"))
		automatic := f.start("release.update.automatic", deadlined(map[string]any{"enabled": true, "scope": "download-and-install"}))
		if effect := f.answer(rules.WriteAutomatic, map[string]any{
			"result": "confirmed", "enabled": true, "scope": "download-and-install",
		}); effect.Enabled == nil || !*effect.Enabled || value(effect.Scope) != "download-and-install" {
			t.Fatalf("%+v", effect)
		}
		written := f.perform(automatic, nil)
		if string(written.Data) != `{"status":"confirmed","enabled":true,"scope":"download-and-install"}` {
			t.Fatal(string(written.Data))
		}
		got := decode[wire.ReleaseUpdatePreference](t, written)
		if got.Status != "confirmed" || !got.Enabled || value(got.Scope) != "download-and-install" || got.Code != nil {
			t.Fatalf("%+v", got)
		}
	})
}
