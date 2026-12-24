package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// refolded is d with its one folder changed.
func refolded(d *document.Object, path string, value any) *document.Object {
	folder, _ := d.List("computer.workspaces")[0].(*document.Object)
	return d.With("computer.workspaces", []any{folder.With(path, value)})
}

// What was to be taken away stays taken over another document, and nothing else
// of the document it was asked for does.
func TestLoweredTakesAwayWhatWasAskedAndNoMore(t *testing.T) {
	d := rich(t)
	folder, _ := d.List("computer.workspaces")[0].(*document.Object)
	other := folder.With("workspaceId", "00000000-0000-4000-8000-0000000000bb").With("root", "/other")
	forgotten, err := ClearHost(d)
	if err != nil {
		t.Fatal(err)
	}
	unrouted, err := ClearRoute(d)
	if err != nil {
		t.Fatal(err)
	}
	unforgotten := d.With("nativeHosts.codex.executablePath", "/opt/another")
	for name, row := range map[string]struct {
		lowered, next, want *document.Object
	}{
		"a folder removed, another added": {d.With("computer.workspaces", []any{}),
			d.With("computer.workspaces", []any{folder, other}), d.With("computer.workspaces", []any{other})},
		"read only":             {refolded(d, "access", "read"), d.With("computer.name", "Desk"), refolded(d, "access", "read").With("computer.name", "Desk")},
		"no Git history":        {refolded(d, "gitHistoryApproved", false), d, refolded(d, "gitHistoryApproved", false)},
		"a path beside another": {refolded(d, "excludedPaths", []any{docRoot + "/a"}), refolded(d, "excludedPaths", []any{docRoot + "/b"}), refolded(d, "excludedPaths", []any{docRoot + "/b", docRoot + "/a"})},
		"commands":              {d.With("computer.commands", "none"), d, d.With("computer.commands", "none")},
		"fewer commands since":  {d.With("computer.commands", "verification"), d.With("computer.commands", "none"), d.With("computer.commands", "none")},
		"the file policy":       {d.With("computer.filePolicy", ""), d, d.With("computer.filePolicy", "")},
		"Codex":                 {forgotten, d, forgotten},
		"another Codex since":   {forgotten, unforgotten, unforgotten.With("nativeHosts.taskRoute", nil)},
		"the Task route":        {unrouted, d, d.With("nativeHosts.taskRoute", nil)},
		"nothing":               {d.With("computer.name", "Desk"), d, d},
	} {
		got := Lowered(d, row.lowered, row.next)
		// What a check proved of the approval is judged by unbound alone.
		if want := unbound(row.want); !document.Same(got, want) {
			t.Errorf("%s\n%s\n%s", name, document.Compact(got), document.Compact(want))
		}
		if again := Lowered(row.next, got, got); !document.Same(again, got) {
			t.Error(name, "is not the same over itself")
		}
	}
}

// The policy of the approved roots gives more than the earlier one, so choosing
// it takes nothing away.
func TestAWiderFilePolicyTakesNothingAway(t *testing.T) {
	wide := rich(t).With("computer.filePolicy", "approved-roots-v1")
	narrow := wide.With("computer.filePolicy", "")
	if got := Lowered(narrow, wide, narrow); !document.Same(got, unbound(narrow)) {
		t.Errorf("wider\n%s", document.Compact(got))
	}
	if got := Lowered(wide, narrow, wide); got.Text("computer.filePolicy") != "" {
		t.Errorf("narrower\n%s", document.Compact(got))
	}
}

func TestFewerCommandsReadsTheChoice(t *testing.T) {
	d := rich(t)
	for name, row := range map[string]struct {
		before, after string
		fewer         bool
	}{
		"none for all": {"workspace", "none", true}, "some for all": {"workspace", "verification", true},
		"the same": {"none", "none", false}, "more": {"none", "verification", false},
	} {
		if FewerCommands(d.With("computer.commands", row.before), d.With("computer.commands", row.after)) != row.fewer {
			t.Error(name)
		}
	}
}

func TestNothingIsHeldOnlyWithoutBoth(t *testing.T) {
	if !(HeldAccess{}).None() || (HeldAccess{Unknown: true}).None() || (HeldAccess{Reductions: []Reduction{{rich(t), rich(t)}}}).None() {
		t.Fatal("what is held is misjudged")
	}
}
