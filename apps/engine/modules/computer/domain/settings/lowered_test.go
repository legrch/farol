package settings

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/tests/support/documentfixture"
)

// What was to be taken away stays taken over another document, and nothing else
// of the document it was asked for does.
func TestLoweredTakesAwayWhatWasAskedAndNoMore(t *testing.T) {
	d := documentfixture.Rich(t)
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
	updated := d.With("nativeHosts.codex.executableSha256", strings.Repeat("f", 64)).With("nativeHosts.codex.version", "0.154.0")
	updateForgotten, err := ClearHost(updated)
	if err != nil {
		t.Fatal(err)
	}
	checked := d.With("nativeHosts.taskRoute.hostGeneration", 7.0)
	approved := d.With("nativeHosts.taskRoute.approvedAt", "2026-12-24T00:00:00.000Z")
	for name, row := range map[string]struct {
		lowered *document.Object
		next    *document.Object
		want    *document.Object
	}{
		"a folder removed, another added": {d.With("computer.workspaces", []any{}),
			d.With("computer.workspaces", []any{folder, other}), d.With("computer.workspaces", []any{other})},
		"read only":             {documentfixture.Refolded(d, "access", "read"), d.With("computer.name", "Desk"), documentfixture.Refolded(d, "access", "read").With("computer.name", "Desk")},
		"no Git history":        {documentfixture.Refolded(d, "gitHistoryApproved", false), d, documentfixture.Refolded(d, "gitHistoryApproved", false)},
		"a path beside another": {documentfixture.Refolded(d, "excludedPaths", []any{documentfixture.Root + "/a"}), documentfixture.Refolded(d, "excludedPaths", []any{documentfixture.Root + "/b"}), documentfixture.Refolded(d, "excludedPaths", []any{documentfixture.Root + "/b", documentfixture.Root + "/a"})},
		"commands":              {d.With("computer.commands", "none"), d, d.With("computer.commands", "none")},
		"fewer commands since":  {d.With("computer.commands", "verification"), d.With("computer.commands", "none"), d.With("computer.commands", "none")},
		"the file policy":       {d.With("computer.filePolicy", ""), d, d.With("computer.filePolicy", "")},
		"Codex":                 {forgotten, d, forgotten},
		"another Codex since":   {forgotten, unforgotten, unforgotten.With("nativeHosts.taskRoute", nil)},
		"Codex, updated since":  {forgotten, updated, updateForgotten},
		"the Task route":        {unrouted, d, d.With("nativeHosts.taskRoute", nil)},
		"the route of a check":  {unrouted, checked, checked.With("nativeHosts.taskRoute", nil)},
		"a route approved anew": {unrouted, approved, approved},
		"a checked route":       {checked, d, d},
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
	wide := documentfixture.Rich(t).With("computer.filePolicy", "approved-roots-v1")
	narrow := wide.With("computer.filePolicy", "")
	if got := Lowered(narrow, wide, narrow); !document.Same(got, unbound(narrow)) {
		t.Errorf("wider\n%s", document.Compact(got))
	}
	if got := Lowered(wide, narrow, wide); got.Text("computer.filePolicy") != "" {
		t.Errorf("narrower\n%s", document.Compact(got))
	}
}

func TestFewerCommandsReadsTheChoice(t *testing.T) {
	d := documentfixture.Rich(t)
	for name, row := range map[string]struct {
		before string
		after  string
		fewer  bool
	}{
		"none for all":         {"workspace", "none", true},
		"some for all":         {"workspace", "verification", true},
		"full to workspace":    {"full", "workspace", true},
		"full to verification": {"full", "verification", true},
		"no automatic full":    {"workspace", "full", false},
		"the same":             {"none", "none", false},
		"more":                 {"none", "verification", false},
	} {
		if FewerCommands(d.With("computer.commands", row.before), d.With("computer.commands", row.after)) != row.fewer {
			t.Error(name)
		}
	}
}

func TestTakesAwayCountsWhateverElseIsGiven(t *testing.T) {
	m := documentfixture.TakingsOf(t, ClearHost)
	full := documentfixture.Crowded(m.D)
	for name, row := range map[string]struct {
		before    *document.Object
		candidate *document.Object
		want      bool
	}{
		"the same":                    {m.D, m.D, false},
		"the same, too many to weigh": {full, documentfixture.Crowded(m.D), false},
		"too many, then renamed":      {full, full.With("computer.name", "Desk"), true},
		"a name":                      {m.D, m.Renamed, false},
		"a folder replaced":           {m.D, m.Removed, true},
		"no folder left":              {m.D, m.Empty, true},
		"no folder left, then none":   {m.Empty, m.Empty.With("computer.commands", "none"), true},
		"fewer commands":              {m.D, m.Fewer, true},
		"more commands":               {m.Fewer, m.D, false},
		"Codex forgotten":             {m.D, m.Forgotten, true},
		"Codex forgotten, unrouted":   {m.D.With("nativeHosts.taskRoute", nil), m.Forgotten, true},
		"Codex chosen":                {m.Forgotten, m.D, false},
		"read only":                   {m.D, m.Read, true},
		"writing given":               {m.Read, m.D, false},
	} {
		if got := TakesAway(row.before, row.candidate); got != row.want {
			t.Error(name, got)
		}
	}
}
