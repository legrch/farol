package audit

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestARecordedEntryIsResolvedAgainstTheOwnersIndex(t *testing.T) {
	in := valid()
	in["target"] = map[string]any{"relativePath": "a/b"}
	raw, _ := json.Marshal(in)
	labels := []Label{{"ws", "Project"}}
	id, other := "ws", "ws "
	entry, ok := Recorded(raw, &id, labels)
	if !ok || *entry.Target.Workspace != "Project" || *entry.Target.WorkspaceIdentity != Identity("ws") || *entry.Target.RelativePath != "a/b" {
		t.Fatalf("%+v %v", entry.Target, ok)
	}
	entry, ok = Recorded(raw, &other, labels)
	if !ok || *entry.Target.Workspace != unknownWorkspace || entry.Target.WorkspaceIdentity != nil || entry.Target.RelativePath != nil {
		t.Fatalf("%+v %v", entry.Target, ok)
	}
	entry, ok = Recorded(raw, nil, labels)
	if !ok || entry.Target.Workspace != nil || entry.Target.RelativePath != nil {
		t.Fatalf("%+v %v", entry.Target, ok)
	}
	in["target"] = map[string]any{"workspaceIdentity": Identity("ws")}
	raw, _ = json.Marshal(in)
	if _, ok := Recorded(raw, nil, labels); ok {
		t.Fatal("a writer supplied an identity")
	}
}

func TestAStoredLineKeepsItsTimeAndAStoredLabelItsShape(t *testing.T) {
	raw, _ := json.Marshal(valid())
	if at, ok := Time(raw); !ok || at != 1 {
		t.Fatal(at, ok)
	}
	if _, ok := Time([]byte("{")); ok {
		t.Fatal("torn")
	}
	if label, ok := StoredLabel("ws", []byte("5")); !ok || label.Label != unrepresentable {
		t.Fatal(label, ok)
	}
	if _, ok := StoredLabel("bad!", []byte(`"x"`)); ok {
		t.Fatal("bad identifier")
	}
}

// What a stored line says of its workspace holds only as far as its identity
// is proven by a current label: the support report reads these lines.
func TestAStoredLineKeepsNoNameItsIdentityDoesNotProve(t *testing.T) {
	labels := []Label{{"w", "Owner Docs"}}
	line := func(target map[string]any) Target {
		in := valid()
		in["target"] = target
		raw, _ := json.Marshal(in)
		entry, ok := Stored(raw, labels)
		if !ok {
			t.Fatal(string(raw))
		}
		return entry.Target
	}
	for _, name := range []string{"My private sentence", "Owner Docs\n", "w"} {
		for _, identity := range []any{nil, Identity("removed")} {
			target := map[string]any{
				"workspace":    name,
				"relativePath": "private notes.txt",
			}
			if identity != nil {
				target["workspaceIdentity"] = identity
			}
			got := line(target)
			if got.Workspace == nil || *got.Workspace != unknownWorkspace || got.WorkspaceIdentity != nil || got.RelativePath != nil {
				t.Fatalf("%q %+v", name, got)
			}
		}
	}
	got := line(map[string]any{
		"workspace":         "An old name",
		"workspaceIdentity": Identity("w"),
		"relativePath":      "README.md",
	})
	if *got.Workspace != "Owner Docs" || *got.WorkspaceIdentity != Identity("w") || *got.RelativePath != "README.md" {
		t.Fatalf("%+v", got)
	}
}

const identifier = "11111111-2222-4333-8444-555555555555"

func TestConnectorRowsKeepTheirStoredSpellingAndOrder(t *testing.T) {
	const original = `{"id":"11111111-2222-4333-8444-555555555555","at":1,"source":"ChatGPT","kind":"computer_workspace_list","target":{},"outcome":"done","code":null,"durationMs":1}` + "\n"
	for _, source := range []string{"ChatGPT", "Claude"} {
		line := strings.Replace(original, "ChatGPT", source, 1)
		entry, ok := Stored([]byte(line), nil)
		if !ok || string(Line(entry)) != line {
			t.Fatalf("%s changed to %s", line, Line(entry))
		}
	}
}
