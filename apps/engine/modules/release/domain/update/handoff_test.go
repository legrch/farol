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
