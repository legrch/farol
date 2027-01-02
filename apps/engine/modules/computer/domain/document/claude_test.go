package document

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// These fixtures cover the saved document only. The computer may have no matching folders.
func TestClaudeDocuments(t *testing.T) {
	const fixtures = "../../../../../../tests/fixtures/"
	raw, err := os.ReadFile(fixtures + "settings-first-run.json")
	if err != nil {
		t.Fatal(err)
	}
	first, err := Read(raw)
	if err != nil || !bytes.Equal(File(first), raw) {
		t.Fatalf("first run changed: %v", err)
	}
	data, err := os.ReadFile(fixtures + "claude-grant.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name   string
		Valid  bool
		Claude json.RawMessage
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, example := range cases {
		t.Run(example.Name, func(t *testing.T) {
			saved := first
			if example.Claude != nil {
				value, err := Decode(example.Claude)
				if err != nil {
					t.Fatal(err)
				}
				saved = first.With("connectors.claude", value)
			}
			got, err := Read(File(saved))
			if (err == nil) != example.Valid || err == nil && !bytes.Equal(File(got), File(saved)) {
				t.Fatalf("expected valid=%v and unchanged bytes, got %v", example.Valid, err)
			}
		})
	}
}

func TestClaudeFolderLimit(t *testing.T) {
	first, err := Default(firstComputer)
	if err != nil {
		t.Fatal(err)
	}
	var folders []any
	for i := range 65 {
		folders = append(folders, New(Pair{"workspaceId", fmt.Sprintf("00000000-0000-4000-8000-%012d", i)}, Pair{"access", "read"}))
	}
	saved := first.With("connectors.claude", New(Pair{"generation", 1.0}, Pair{"enabled", false}, Pair{"folders", folders[:64]}, Pair{"commands", "none"}))
	if _, err := Parse(saved); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(saved.With("connectors.claude.folders", folders)); err == nil {
		t.Fatal("accepted 65 folders")
	}
}
