package update

import "testing"

func TestRestartReadsOnlyAnExactAnswer(t *testing.T) {
	for name, test := range map[string]struct {
		answer Handoff
		phase  Phase
		code   string
	}{
		"accepted":             {Handoff{Status: Accepted}, Applying, ""},
		"accepted with a code": {Handoff{Accepted, "A"}, Applying, ""},
		"unknown":              {Handoff{Unknown, "UPDATE_X"}, Failed, "UPDATE_X"},
		"unrecognized":         {Handoff{Status: "lost"}, Failed, handoffUnknown},
		"nothing":              {Handoff{}, Failed, handoffUnknown},
		"refusal without code": {Handoff{Status: Blocked}, Failed, handoffUnknown},
		"unknown without code": {Handoff{Status: Unknown}, Failed, handoffUnknown},
	} {
		h := ready(t, off)
		h.do(Command{Kind: Restart})
		h.answer(Apply, test.answer)
		if view := h.state.View(); view.Phase != test.phase || view.Code != test.code {
			t.Errorf("%s: %+v", name, view)
		}
		h.do(Command{Kind: Restart})
		h.sent()
	}
}

func TestAnUnreadableRestoreAnswerIsUnknown(t *testing.T) {
	for _, answer := range []Handoff{{Status: "lost"}, {}, {Status: Blocked}, {Status: Unknown}} {
		for action, restored := range map[Action]Restored{
			Recover: {RecoveryVersion: "2.0.0"}, Rollback: {RollbackVersion: "1.0.0"},
		} {
			h := initialized(t, off, restored)
			h.do(Command{Kind: Restore, Action: action})
			h.answer(RestorePrevious, answer)
			if view := h.state.View(); view.Phase != Failed || view.Code != handoffUnknown || !view.RecoveryRequired {
				t.Fatalf("%s %+v: %+v", action, answer, view)
			}
			h.sendsNothingAgain()
		}
	}
}

func TestAnAcceptedRestoreStaysApplying(t *testing.T) {
	h := initialized(t, off, Restored{RecoveryVersion: "2.0.0"})
	h.do(Command{Kind: Restore, Action: Recover})
	h.answer(RestorePrevious, Handoff{Status: Accepted})
	if view := h.state.View(); view.Phase != Applying {
		t.Fatalf("%+v", view)
	}
	h.sendsNothingAgain()
}

func TestAConfirmationBindsTheShownVersion(t *testing.T) {
	h := ready(t, off)
	h.do(Command{Kind: ConfirmRestart, Version: ""})
	h.sent()
	h.do(Command{Kind: ConfirmRestart, Version: "3.0.0"})
	h.sent()
	h.do(Command{Kind: ConfirmRestart, Version: "2.0.0"})
	h.sent(Apply)
	if got := h.waiting(Apply).Confirmed; got != "2.0.0" {
		t.Fatal(got)
	}
}

func TestOnlyTheInstallingScopeRestartsWhenIdle(t *testing.T) {
	for _, choice := range []Preference{off, auto} {
		h := ready(t, choice)
		h.do(Command{Kind: ScheduledCheck})
		h.sent()
	}
	h := ready(t, full)
	h.do(Command{Kind: ScheduledCheck})
	h.sent(Apply)
}

// What the view says is what the timer does next.
func TestTheViewSaysWhetherTheTimerInstalls(t *testing.T) {
	blocks := []string{"", "UPDATE_WORK_PENDING", "UPDATE_BROWSER_STATE_UNKNOWN", "UPDATE_DISK_FULL", "UPDATE_ADMISSION_UNKNOWN"}
	for _, choice := range []Preference{off, auto, full} {
		for _, blocked := range blocks {
			for _, postponed := range []bool{false, true} {
				h := ready(t, choice)
				if blocked != "" {
					h.do(Command{Kind: Restart})
					h.answer(Apply, Handoff{Blocked, blocked})
				}
				if postponed {
					h.do(Command{Kind: Later})
				}
				said := h.state.View().InstallsByItself
				if want := choice == full && !postponed && (blocked == "" || retryable(blocked)); said != want {
					t.Errorf("%+v, %q, later %t: %t", choice, blocked, postponed, said)
				}
				h.do(Command{Kind: ScheduledCheck})
				if installs := len(h.kinds()) == 1 && h.kinds()[0] == Apply; installs != said {
					t.Errorf("%+v, %q, later %t: says %t, does %v", choice, blocked, postponed, said, h.kinds())
				}
			}
		}
	}
}

func TestOnlyAReadyPackageInstallsByItself(t *testing.T) {
	h := available(t, full)
	if h.state.View().InstallsByItself {
		t.Fatal("offered")
	}
	h = ready(t, full)
	h.do(Command{Kind: SetAutomatic})
	if h.state.View().InstallsByItself {
		t.Fatal("while the choice is written")
	}
	h.answer(WriteAutomatic, off)
	if h.state.View().InstallsByItself {
		t.Fatal("turned off")
	}
}
