package update

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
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
	if slices.ContainsFunc(codes, rules.Recheckable) {
		t.Error("a recheckable code has two owners")
	}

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
	for _, code := range shared.Table {
		if !found[code] {
			t.Errorf("%s is in no port of the table", code)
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
