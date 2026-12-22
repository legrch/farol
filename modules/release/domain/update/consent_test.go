package update

import (
	"reflect"
	"slices"
	"testing"
)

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

// announcing starts an automatic download and holds its announcement.
func announcing(t *testing.T) *harness {
	t.Helper()
	h := initialized(t, auto, Restored{})
	h.holding = true
	h.do(Command{Kind: ScheduledCheck})
	h.answer(Publish, Done{})
	h.answer(Discover, foundA())
	h.answer(Publish, Done{})
	if phase := h.state.View().Phase; phase != Downloading {
		t.Fatal(phase)
	}
	return h
}

// withdrawals are choices that leave no present consent for unasked work.
var withdrawals = map[string]func(*harness){
	"turned off": func(h *harness) {
		h.do(Command{Kind: SetAutomatic})
		h.answer(WriteAutomatic, off)
	},
	"being turned off": func(h *harness) { h.do(Command{Kind: SetAutomatic}) },
	"being rewritten":  func(h *harness) { h.do(Command{Kind: SetAutomatic, Enabled: true}) },
	"refused": func(h *harness) {
		h.do(Command{Kind: SetAutomatic, Enabled: true})
		h.answer(WriteAutomatic, Preference{Status: PreferenceRefused, Code: "UPDATE_OFFLINE"})
	},
	"quit choice being written": func(h *harness) { h.do(Command{Kind: SetOnQuit, Enabled: true}) },
}

func TestAWithdrawnOptInStopsAnAnnouncedDownload(t *testing.T) {
	for name, withdraw := range withdrawals {
		for _, published := range []Answer{Done{}, Lost{}} {
			h := announcing(t)
			scheduled := h.call
			withdraw(h)
			h.answer(Publish, Done{})
			h.sent()
			h.done = nil
			effect := h.waiting(Publish)
			h.held = slices.DeleteFunc(h.held, func(held Effect) bool { return held.ID == effect.ID })
			h.apply(Reply{effect.ID, published})
			want := []Completion{{Call: scheduled, Command: ScheduledCheck}}
			if !reflect.DeepEqual(h.done, want) {
				t.Fatalf("%s: %+v", name, h.done)
			}
			if view := h.state.View(); view.Phase != Available || view.Version != "2.0.0" {
				t.Fatalf("%s: %+v", name, view)
			}
			// The offer is whole again and the lane free: the explicit command takes it.
			h.holding = false
			h.do(Command{Kind: Download})
			h.sent(Transfer)
		}
	}
}

func TestAnOptInStillPresentDownloadsAfterTheAnnouncement(t *testing.T) {
	h := announcing(t)
	h.do(Command{Kind: SetAutomatic})
	h.answer(WriteAutomatic, off)
	h.do(Command{Kind: SetAutomatic, Enabled: true})
	h.answer(WriteAutomatic, auto)
	h.answer(Publish, Done{})
	h.sent(Transfer)
}

func TestTheOptInSettlingAfterAWithdrawalDownloadsAgain(t *testing.T) {
	h := announcing(t)
	h.do(Command{Kind: SetAutomatic, Enabled: true})
	h.answer(Publish, Done{})
	h.holding = false
	h.answer(Publish, Done{})
	h.answer(WriteAutomatic, auto)
	h.sent(Transfer)
}

func TestAnExplicitDownloadIgnoresTheOptIn(t *testing.T) {
	for name, withdraw := range withdrawals {
		h := available(t, auto)
		h.holding = true
		h.do(Command{Kind: Download})
		withdraw(h)
		h.answer(Publish, Done{})
		if got := h.waiting(Transfer); got.ID == 0 {
			t.Fatal(name)
		}
	}
}

func TestAWriteStopsAnAnnouncedInstallWhenIdle(t *testing.T) {
	for _, blocked := range []string{"", "UPDATE_WORK_PENDING"} {
		h := ready(t, full)
		if blocked != "" {
			h.do(Command{Kind: Restart})
			h.answer(Apply, Handoff{Blocked, blocked})
		}
		before := h.state.View()
		h.holding = true
		h.do(Command{Kind: ScheduledCheck})
		// The automatic choice itself cannot be written while applying.
		h.do(Command{Kind: SetAutomatic})
		if got := h.done[0].Written; got.Status != PreferenceRefused {
			t.Fatalf("%+v", got)
		}
		h.do(Command{Kind: SetOnQuit, Enabled: true})
		h.answer(Publish, Done{})
		h.sent()
		h.answer(Publish, Done{})
		if len(h.done) != 1 || h.done[0].Failed || h.done[0].Command != ScheduledCheck {
			t.Fatalf("%+v", h.done)
		}
		view := h.state.View()
		view.OnQuit = before.OnQuit
		if view != before {
			t.Fatalf("%+v, want %+v", view, before)
		}
		// The settled choice lets the next timer install.
		h.holding = false
		h.answer(WriteQuitPreference, Preference{Status: Confirmed, Enabled: true, Scope: OnNormalQuit})
		h.do(Command{Kind: ScheduledCheck})
		h.sent(Apply)
	}
}

func TestAnExplicitRestartIgnoresAnOutstandingWrite(t *testing.T) {
	h := ready(t, full)
	h.holding = true
	h.do(Command{Kind: Restart})
	h.do(Command{Kind: SetOnQuit, Enabled: true})
	h.answer(Publish, Done{})
	h.waiting(Apply)
}

// An abandoned write may still land, so no later Close confirms it. A write
// that failed is over.
func TestAnAbandonedPreferenceWriteLeavesCloseUnconfirmed(t *testing.T) {
	writes := map[EffectKind]struct {
		command CommandKind
		code    string
	}{
		WriteAutomatic:      {SetAutomatic, "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN"},
		WriteQuitPreference: {SetOnQuit, "UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN"},
	}
	for kind, write := range writes {
		for _, abandoned := range []bool{true, false} {
			h := initialized(t, off, Restored{})
			h.do(Command{Kind: write.command, Enabled: true})
			answer, code := Answer(Lost{}), ""
			if abandoned {
				answer, code = Expired{}, write.code
			}
			h.answer(kind, answer)
			if len(h.done) != 1 || h.done[0].Written.Status != PreferenceUnknown || h.done[0].Written.Code != write.code {
				t.Fatalf("%s: %+v", kind, h.done)
			}
			if h.state.HandoffSafe() {
				t.Errorf("%s: safe to hand over an unknown choice", kind)
			}
			for range 2 {
				h.do(Command{Kind: Close})
				if len(h.done) != 1 || h.done[0].Failed != abandoned || h.done[0].Code != code {
					t.Errorf("%s, abandoned %t: %+v", kind, abandoned, h.done)
				}
			}
		}
	}
}
