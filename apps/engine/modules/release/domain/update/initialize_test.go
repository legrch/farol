package update

import "testing"

func TestNothingRunsBeforeInitialize(t *testing.T) {
	h := start(t, allPorts())
	for _, kind := range []CommandKind{
		Check, ManualCheck, ScheduledCheck, Download, Skip, Later, Restart, PrepareLocal, Acknowledge,
		SetAutomatic, SetOnQuit,
	} {
		h.do(Command{Kind: kind, Manual: true})
		h.sent()
		if len(h.done) != 1 {
			t.Errorf("%s did not complete: %v", kind, h.done)
		}
	}
}

func TestInitializeReadsChoicesBeforeRecoveryOnce(t *testing.T) {
	h := start(t, allPorts())
	h.do(Command{Kind: Initialize})
	h.sent(ReadQuitPreference)
	h.do(Command{Kind: Initialize})
	h.sent()
	h.answer(ReadQuitPreference, Lost{})
	h.sent(ReadAutomatic)
	h.answer(ReadAutomatic, Lost{})
	h.sent(RecoverRetained)
	h.answer(RecoverRetained, Lost{})
	view := h.state.View()
	if view.Code != "UPDATE_RECOVERY_UNAVAILABLE" || !view.RecoveryRequired ||
		view.Automatic.Code != "UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE" || view.OnQuit.Code != "UPDATE_QUIT_PREFERENCE_UNREADABLE" {
		t.Fatalf("%+v", view)
	}
}

func TestAnUnintelligibleChoiceIsNotConsent(t *testing.T) {
	for name, answer := range map[string]Preference{
		"empty":   {},
		"scope":   {Status: Confirmed, Enabled: true, Scope: "other"},
		"refused": {Status: PreferenceRefused, Code: "A"},
		"enabled": {Status: PreferenceBlocked, Enabled: true, Code: "A"},
	} {
		h := start(t, Ports{ReadAutomatic: true})
		h.do(Command{Kind: Initialize})
		h.answer(ReadAutomatic, answer)
		if held := h.state.AutomaticPreference(); held.Status != PreferenceBlocked || held.Enabled {
			t.Errorf("%s: %+v", name, held)
		}
	}
	for name, answer := range map[string]Preference{
		"scope":   {Status: Confirmed, Enabled: true, Scope: DownloadAndInstall},
		"code":    {Status: Confirmed, Enabled: true, Scope: OnNormalQuit, Code: "A"},
		"blocked": {Status: PreferenceBlocked, Code: "not a code"},
		"enabled": {Status: PreferenceUnknown, Enabled: true, Code: "A"},
	} {
		h := start(t, Ports{ReadOnQuit: true})
		h.do(Command{Kind: Initialize})
		h.answer(ReadQuitPreference, answer)
		if held := h.state.OnQuitPreference(); held.Code != "UPDATE_QUIT_PREFERENCE_INVALID" || held.Enabled {
			t.Errorf("%s: %+v", name, held)
		}
	}
}

// A restart that did not begin is said with the update that is still ready.
func TestARestartThatDidNotBeginNeedsTheOwnerToRepeatIt(t *testing.T) {
	h := initialized(t, full, Restored{Retained: true, Package: packageA, BlockedBy: helperNotStarted})
	if view := h.state.View(); view.Phase != Ready || view.BlockedBy != helperNotStarted || view.InstallsByItself {
		t.Fatalf("%+v", view)
	}
	h.do(Command{Kind: ScheduledCheck})
	h.do(Command{Kind: Restart})
	h.sent()
	h.do(Command{Kind: ConfirmRestart, Version: packageA.Version})
	h.sent(Apply)
	// Nor does a Quit repeat it, with everything automatic.
	h = initialized(t, full, Restored{Retained: true, Package: packageA, BlockedBy: helperNotStarted})
	h.do(quit(2_000))
	h.sent()
	if got := receipt(t, h); got != (Receipt{ReceiptBlocked, helperNotStarted}) {
		t.Fatalf("%+v", got)
	}
}
