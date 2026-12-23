package audit

import (
	"encoding/json"
	"os"
	"testing"
)

func TestOwnerTextMatchesTheFrozenRows(t *testing.T) {
	raw, err := os.ReadFile("testdata/text.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Value         json.RawMessage
		Label         string
		Path, Command *string
	}
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) == 0 {
		t.Fatal(err)
	}
	for _, row := range rows {
		target, ok := parseTarget(Marshal(map[string]json.RawMessage{"workspace": row.Value, "relativePath": row.Value, "command": row.Value}))
		if !ok {
			t.Fatalf("%.60s refused", row.Value)
		}
		if *target.Workspace != row.Label || *target.RelativePath != *row.Path || *target.Command != *row.Command {
			t.Errorf("%.60s: label %.60q path %.60q command %q", row.Value, *target.Workspace, *target.RelativePath, *target.Command)
		}
	}
}

func TestALabelNeedsAWorkspaceIdentifier(t *testing.T) {
	if label, ok := NewLabel("ws 1.(a)@b-_", " a\tb "); !ok || label.Label != " ab " {
		t.Fatalf("%+v %v", label, ok)
	}
	for _, id := range []string{"", "bad id!", "[x]", string(make([]byte, 161))} {
		if _, ok := NewLabel(id, "x"); ok {
			t.Errorf("%q granted a label", id)
		}
	}
}

func TestAnAmbiguousIndexBindsNothing(t *testing.T) {
	labels := []Label{{"a", "one"}, {"a", "two"}}
	if _, ok := match(labels, func(l Label) bool { return l.WorkspaceID == "a" }); ok {
		t.Fatal("bound")
	}
	if len(Identity("a")) != 64 {
		t.Fatal("identity")
	}
}
