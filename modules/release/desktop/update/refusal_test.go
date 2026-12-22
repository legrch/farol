package update

import (
	"slices"
	"testing"

	rules "github.com/legrch/farol/modules/release/domain/update"
)

// given collects the codes the ports of the scenario table give: in a refusal, a
// status and a notice.
func given(node any, codes map[string]bool) {
	switch node := node.(type) {
	case []any:
		for _, entry := range node {
			given(entry, codes)
		}
	case map[string]any:
		for key, entry := range node {
			if code, ok := entry.(string); ok && (key == "code" || key == "blockedBy") && code != "" {
				codes[code] = true
				continue
			}
			given(entry, codes)
		}
	}
}

// The closed list is the table's, no wider and no narrower. Its two malformed
// codes are there to be refused.
func TestTheClosedCodesAreTheOnesTheScenarioPortsGive(t *testing.T) {
	loaded := loadTable(t)
	found := map[string]bool{}
	for _, row := range loaded.Cases {
		for _, step := range loaded.steps(t, row) {
			given(step["reply"], found)
			given(step["with"], found)
		}
	}
	for code := range found {
		if malformed := code == "not a code" || code == "bad-code"; accepted(code) == malformed {
			t.Errorf("%q accepted %v", code, accepted(code))
		}
	}
	for _, code := range codes {
		if !found[code] {
			t.Errorf("%s is in no port of the table", code)
		}
		if rules.Recheckable(code) {
			t.Errorf("%s has two owners", code)
		}
	}
	if len(loaded.Codes) != 4 {
		t.Fatal(loaded.Codes)
	}
	for class, listed := range loaded.Codes {
		if slices.ContainsFunc(listed, func(code string) bool { return !accepted(code) }) {
			t.Errorf("a %s code is not accepted: %v", class, listed)
		}
	}
}
