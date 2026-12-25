package update

import (
	"testing"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// A write that outlasts its caller is seen in the state also when no port reads
// the choice, and an unknown one never shows the asked value.
func TestAWriteThatEndsLateIsSeenInTheState(t *testing.T) {
	for _, row := range []struct {
		name         string
		body         map[string]any
		status, code string
		enabled      bool
	}{
		{"confirmed", map[string]any{"result": "confirmed", "enabled": true, "scope": "install-on-normal-quit"}, "confirmed", "", true},
		{"lost", map[string]any{"result": "lost"}, "unknown", "UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			bubble(t, func(f *fixture) {
				f.opened(ported("writeOnQuit"))
				written := f.start("release.update.onquit", map[string]any{"deadlineMillis": within(time.Second), "enabled": true})
				write := f.take(rules.WriteQuitPreference)
				time.Sleep(time.Second)
				is(t, result(t, written), "unknown", "update_command_pending")
				if held := f.state().HeldInstallOnQuitPreference; held == nil || held.Enabled || held.Status == "confirmed" {
					t.Fatalf("while writing %+v", held)
				}
				is(t, f.reply(write, row.body), "ok", "")
				state := f.state()
				held := state.HeldInstallOnQuitPreference
				if held == nil || held.Status != row.status || held.Enabled != row.enabled || value(held.Code) != row.code {
					t.Fatalf("%+v", held)
				}
				// No port reads either choice, so the view shows none, and one that
				// cannot be written is not known.
				if state.View.InstallOnQuitPreference != nil || state.HeldAutomaticUpdatePreference != nil {
					t.Fatalf("%+v", state)
				}
			})
		})
	}
}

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
