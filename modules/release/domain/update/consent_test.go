package update

import "testing"

func TestAnUnrecognizedScopeIsRefused(t *testing.T) {
	h := initialized(t, off, Restored{})
	for _, scope := range []Scope{"install-only", OnNormalQuit} {
		h.do(Command{Kind: SetAutomatic, Enabled: true, Scope: scope})
		h.sent()
		if got := h.done[0].Written; got.Status != PreferenceRefused || got.Code != "UPDATE_AUTOMATIC_PREFERENCE_INVALID" {
			t.Fatal(got)
		}
	}
}

func TestAWriteIsFencedUntilItsExactEcho(t *testing.T) {
	for _, kind := range []CommandKind{SetAutomatic, SetOnQuit} {
		h := initialized(t, off, Restored{})
		h.do(Command{Kind: kind, Enabled: true})
		effect := h.latest()
		if view := h.state.View(); view.Automatic.Enabled || view.OnQuit.Enabled || h.state.HandoffSafe() {
			t.Fatalf("%+v", view)
		}
		h.do(Command{Kind: kind, Enabled: true})
		h.sent()
		h.answer(effect.Kind, Preference{Status: Confirmed, Enabled: false, Scope: effect.Scope})
		if got := h.done[0].Written; got.Status != PreferenceUnknown {
			t.Fatalf("%s: %+v", kind, got)
		}
		h.do(Command{Kind: kind, Enabled: false})
		h.sent()
		if got := h.done[0].Written; got.Status != PreferenceUnknown {
			t.Fatalf("%s rewritten: %+v", kind, got)
		}
	}
}

func TestAConfirmedOptInWakesTheOfferedDownload(t *testing.T) {
	h := available(t, off)
	h.do(Command{Kind: SetAutomatic, Enabled: true})
	h.sent(WriteAutomatic)
	h.answer(WriteAutomatic, auto)
	h.sent(Transfer)
}
