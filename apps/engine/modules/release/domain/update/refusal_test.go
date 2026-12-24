package update

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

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

// The lists and the interval are the same ones the shared scenario table states.
func TestScenarioTableCodes(t *testing.T) {
	data, err := os.ReadFile("../../../../../../tests/fixtures/release-updater-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var loaded struct {
		Constants struct {
			RecheckMs int64 `json:"recheckMs"`
		} `json:"constants"`
		Codes struct {
			Recheckable   []string `json:"recheckable"`
			ConfirmedOnly []string `json:"confirmedOnly"`
			Final         []string `json:"final"`
			Unresolved    []string `json:"unresolved"`
		} `json:"codes"`
	}
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatal(err)
	}
	if RecheckMilliseconds != loaded.Constants.RecheckMs {
		t.Fatalf("recheck interval %d", RecheckMilliseconds)
	}
	if !slices.Equal(recheckable, loaded.Codes.Recheckable) || !slices.Equal(confirmedOnly, loaded.Codes.ConfirmedOnly) {
		t.Fatalf("lists %v %v", recheckable, confirmedOnly)
	}
	for _, code := range loaded.Codes.Final {
		if retryable(code) {
			t.Errorf("final code is retryable: %s", code)
		}
	}
	for _, code := range loaded.Codes.Unresolved {
		if !Unresolved(code) {
			t.Errorf("unresolved code is resolved: %s", code)
		}
	}
	for _, code := range unresolvedStages {
		if !slices.Contains(loaded.Codes.Unresolved, code) {
			t.Errorf("stage code missing from the table: %s", code)
		}
	}
}
