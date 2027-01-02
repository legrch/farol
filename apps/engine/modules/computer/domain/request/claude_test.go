package request

import (
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const pickA = "00000000-0000-4000-8000-000000000001"
const pickB = "00000000-0000-4000-8000-000000000002"
const pickMissing = "00000000-0000-4000-8000-000000000003"

func computerFolders(t *testing.T) *document.Object {
	t.Helper()
	d := first(t)
	for _, item := range []struct {
		id     string
		access string
	}{{pickA, "read"}, {pickB, "write"}} {
		id, access := item.id, item.access
		add, err := (Asked{
			Kind:  "add",
			Input: []byte(`{"id":"` + id + `","home":"/home","root":"/work/` + id + `","label":"A","access":"` + access + `"}`),
		}).Decided()
		if err != nil {
			t.Fatal(err)
		}
		d, err = add(d)
		if err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestClaudeFolderChanges(t *testing.T) {
	initial := computerFolders(t)
	choose, err := (Asked{
		Kind:  "claude",
		Input: []byte(`{"enabled":true,"commands":"workspace","folders":[{"workspaceId":"` + pickB + `","access":"write"},{"workspaceId":"` + pickA + `","access":"read"}]}`),
	}).Decided()
	if err != nil {
		t.Fatal(err)
	}
	both, err := choose(initial)
	if err != nil {
		t.Fatal(err)
	}
	if same, err := choose(both); err != nil || same != both {
		t.Fatal("reordered choices changed the revision", err)
	}
	if grant := settings.Claude(both); len(grant.Folders) != 2 || grant.Folders[0].WorkspaceID != pickA {
		t.Fatal("folders out of order")
	}
	for _, row := range []struct {
		kind       string
		input      string
		generation uint64
		enabled    bool
		folders    int
		access     string
	}{
		{"access", `{"workspaceId":"` + pickB + `","access":"read"}`, 3, true, 2, "read"},
		{"access", `{"workspaceId":"` + pickA + `","access":"write"}`, 2, true, 2, "write"},
		{"remove", `{"workspaceId":"` + pickA + `"}`, 3, true, 1, "write"},
	} {
		edit, err := (Asked{
			Kind:  row.kind,
			Input: []byte(row.input),
		}).Decided()
		if err != nil {
			t.Fatal(err)
		}
		plain, err := edit(initial)
		if err != nil || plain.At("connectors.claude") != nil {
			t.Fatal(row, err)
		}
		next, err := edit(both)
		if err != nil {
			t.Fatal(err)
		}
		got := settings.Claude(next)
		if got.Generation != row.generation || got.Enabled != row.enabled || len(got.Folders) != row.folders || string(got.Folders[len(got.Folders)-1].Access) != row.access || next.Count("revision") != both.Count("revision")+1 {
			t.Fatal(row, got)
		}
		if row.kind == "access" && row.generation == 2 && string(got.Folders[0].Access) != "read" {
			t.Error("a Computer upgrade raised Claude access")
		}
		if row.kind != "remove" {
			continue
		}
		remove, err := (Asked{
			Kind:  "remove",
			Input: []byte(`{"workspaceId":"` + pickB + `"}`),
		}).Decided()
		if err != nil {
			t.Fatal(err)
		}
		last, err := remove(next)
		if err != nil {
			t.Fatal(err)
		}
		if got := settings.Claude(last); got.Enabled || len(got.Folders) != 0 || got.Generation != 4 {
			t.Error(got)
		}
	}
}

func TestClaudeRule(t *testing.T) {
	before := computerFolders(t)
	for _, row := range []struct {
		name    string
		enabled bool
		folders string
		code    string
	}{
		{"unknown", true, `{"workspaceId":"` + pickMissing + `","access":"read"}`, "CLAUDE_FOLDER_NOT_APPROVED"},
		{"too much", true, `{"workspaceId":"` + pickA + `","access":"write"}`, "CLAUDE_FOLDER_NOT_APPROVED"},
		{"missing", true, "", "CLAUDE_FOLDER_REQUIRED"},
		{"off", false, `{"workspaceId":"` + pickMissing + `","access":"read"},{"workspaceId":"` + pickA + `","access":"write"}`, ""},
	} {
		input := `{"enabled":` + strconv.FormatBool(row.enabled) + `,"folders":[` + row.folders + `],"commands":"workspace"}`
		command, err := (Asked{
			Kind:  "claude",
			Input: []byte(input),
		}).Command("")
		if err != nil || command.Rule == nil || !command.SkipUnchanged {
			t.Fatal(row.name, err)
		}
		next, err := command.Rule(before)
		if row.code != "" {
			if settings.RuleCode(err) != row.code || next != nil {
				t.Error(row.name, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		grant := settings.Claude(next)
		if grant.Enabled || len(grant.Folders) != 1 || grant.Folders[0].Access != "read" || grant.Generation != 2 {
			t.Fatal(grant)
		}
		if same, err := command.Rule(next); err != nil || same != next {
			t.Fatal("equal choices written", err)
		}
		full := next.With("connectors.claude.generation", uint64(1<<53-1))
		if same, err := command.Rule(full); err != nil || same != full {
			t.Fatal("equal choices at limit", err)
		}
		if _, err := command.Rule(full.With("connectors.claude.enabled", true)); err == nil {
			t.Fatal("generation overflow")
		}
	}
}
