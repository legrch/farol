package update

import "testing"

// The codes are written out here, so that dropping one from the list fails.
func TestEveryRecheckableRefusalIsClearedByAnExplicitCheckOnly(t *testing.T) {
	for _, code := range []string{
		"UPDATE_CONNECTOR_ACTIVE", "UPDATE_TASK_ROUTE_NEEDS_DRAIN", "UPDATE_BROWSER_OPEN", "UPDATE_BROWSER_BUSY",
		"UPDATE_BROWSER_DRAFT", "UPDATE_WORK_PENDING", "UPDATE_RESTORE_NOT_READY",
	} {
		h := ready(t, off)
		h.do(Command{Kind: Restart})
		h.answer(Apply, Handoff{Blocked, code})
		h.do(Command{Kind: Restart})
		h.sent()
		h.do(Command{Kind: Check})
		if h.state.View().BlockedBy != code {
			t.Errorf("%s: cleared by the timer check", code)
		}
		h.do(Command{Kind: Check, Manual: true})
		h.sent()
		if h.state.View().BlockedBy != "" {
			t.Errorf("%s: not cleared", code)
		}
		h.do(Command{Kind: Restart})
		h.sent(Apply)
	}
}

func TestUnclassifiedAndUnknownRefusalsStay(t *testing.T) {
	for _, code := range []string{
		"UPDATE_BROWSER_STATE_UNKNOWN", "UPDATE_WORK_DRAIN_UNCONFIRMED", "UPDATE_BROWSER_RELEASE_UNCONFIRMED",
		"UPDATE_ADMISSION_UNKNOWN", "TASK_OUTCOME_UNKNOWN", "UPDATE_UNCLASSIFIED",
	} {
		h := ready(t, off)
		h.do(Command{Kind: Restart})
		h.answer(Apply, Handoff{Blocked, code})
		h.do(Command{Kind: Check, Manual: true})
		if h.state.View().BlockedBy != code {
			t.Errorf("%s: cleared", code)
		}
		h.do(Command{Kind: ConfirmRestart, Version: "2.0.0"})
		if code == "UPDATE_BROWSER_STATE_UNKNOWN" {
			h.sent(Apply)
		} else {
			h.sent()
		}
	}
}

func TestCodeSpellingAndUnresolvedCodes(t *testing.T) {
	for code, want := range map[string]bool{
		"A": true, "UPDATE_2": true, "": false, "_A": false, "2A": false, "a": false, "A B": false, "A-B": false,
	} {
		if wellFormed(code) != want {
			t.Errorf("wellFormed %q", code)
		}
	}
	long := "A"
	for range 100 {
		long += "B"
	}
	if !wellFormed(long) || wellFormed(long+"B") {
		t.Error("length bound")
	}
	for code, want := range map[string]bool{
		"X_UNKNOWN_Y": true, "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED": true, "UPDATE_DOWNLOAD_STAGE_CHANGED": true,
		"UPDATE_DOWNLOAD_STAGE_DISPLACED": true, "UPDATE_WORK_DRAIN_UNCONFIRMED": false, "": false,
	} {
		if Unresolved(code) != want {
			t.Errorf("Unresolved %q", code)
		}
	}
}
