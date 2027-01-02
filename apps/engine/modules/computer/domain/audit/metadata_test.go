package audit

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
)

func TestOwnerTextMatchesTheFrozenRows(t *testing.T) {
	raw, err := os.ReadFile("testdata/text.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Value   json.RawMessage
		Label   string
		Path    *string
		Command *string
	}
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) == 0 {
		t.Fatal(err)
	}
	for _, row := range rows {
		target, ok := parseTarget(fields.Marshal(map[string]json.RawMessage{
			"workspace":    row.Value,
			"relativePath": row.Value,
			"command":      row.Value,
		}))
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

// The desktop takes the same digest (apps/desktop/operations/target.test.ts).
func TestNamesAreOneDigestWhateverTheOrder(t *testing.T) {
	const want = "d6328fe1ad68ad32b0a622e1e489a9816fd2cc48651f6dea30b847fab8b04bec"
	one, two := Label{"w1", "One"}, Label{"w2", "Проект 🗂 <&>"}
	if got := Names([]Label{one, two}); got != want || Names([]Label{two, one}) != want {
		t.Fatal(got)
	}
	// Another name, another identity or one workspace fewer is another index.
	for _, other := range [][]Label{{one}, {one, {"w3", two.Label}}, {one, {"w2", "Two"}}, nil} {
		if Names(other) == want {
			t.Fatal(other)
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
