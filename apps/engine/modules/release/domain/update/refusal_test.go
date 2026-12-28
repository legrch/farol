package update

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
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

// given collects the codes that the ports of the scenario table give: in a
// refusal, a status and a notice. A $name stands for its value.
func given(values map[string]any, node any, codes map[string]bool) {
	switch node := node.(type) {
	case string:
		if name, named := strings.CutPrefix(node, "$"); named {
			given(values, values[name], codes)
		}
	case []any:
		for _, entry := range node {
			given(values, entry, codes)
		}
	case map[string]any:
		for key, entry := range node {
			if code, ok := entry.(string); ok && (key == "code" || key == "blockedBy") && code != "" {
				codes[code] = true
				continue
			}
			given(values, entry, codes)
		}
	}
}

// The closed list is the shared fixture's, which the desktop's own test holds
// against the port files, and it admits every code the scenario ports give. The
// table's two malformed codes are there to be refused.
func TestTheClosedCodesAreTheSharedList(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../tests/fixtures/release-update-codes.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared struct {
		Schema, Note              string
		Ports, Desktop, Go, Table []string
	}
	if err := json.Unmarshal(raw, &shared); err != nil {
		t.Fatal(err)
	}
	listed := slices.Concat(shared.Ports, shared.Desktop, shared.Go, shared.Table)
	slices.Sort(listed)
	got := slices.Sorted(slices.Values(codes))
	if !slices.Equal(got, listed) || len(slices.Compact(listed)) != len(got) {
		t.Errorf("closed codes\n got %v\nwant %v", got, listed)
	}
	if slices.ContainsFunc(codes, Recheckable) {
		t.Error("a recheckable code has two owners")
	}

	raw, err = os.ReadFile("../../../../../../tests/fixtures/release-updater-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	type row struct{ Steps []map[string]any }
	var loaded struct {
		Values map[string]any
		Givens map[string]row
		Cases  []row
		Codes  map[string][]string
	}
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, row := range slices.AppendSeq(loaded.Cases, maps.Values(loaded.Givens)) {
		for _, step := range row.Steps {
			given(loaded.Values, step["reply"], found)
			given(loaded.Values, step["with"], found)
		}
	}
	for code := range found {
		if malformed := code == "not a code" || code == "bad-code"; Refusable(code) == malformed {
			t.Errorf("%q refusable %v", code, Refusable(code))
		}
	}
	for _, code := range shared.Table {
		if !found[code] {
			t.Errorf("%s is in no port of the table", code)
		}
	}
	if len(loaded.Codes) != 4 {
		t.Fatal(loaded.Codes)
	}
	for class, listed := range loaded.Codes {
		if slices.ContainsFunc(listed, func(code string) bool { return !Refusable(code) }) {
			t.Errorf("a %s code is not refusable: %v", class, listed)
		}
	}
}
