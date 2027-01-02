package settings

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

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
		"read only":             {refolded(d, "access", "read"), d.With("computer.name", "Desk"), refolded(d, "access", "read").With("computer.name", "Desk")},
		"no Git history":        {refolded(d, "gitHistoryApproved", false), d, refolded(d, "gitHistoryApproved", false)},
		"a path beside another": {refolded(d, "excludedPaths", []any{docRoot + "/a"}), refolded(d, "excludedPaths", []any{docRoot + "/b"}), refolded(d, "excludedPaths", []any{docRoot + "/b", docRoot + "/a"})},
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
		got := lowered(d, row.lowered, row.next)
		// What a check proved of the approval is judged by unbound alone.
		if want := unbound(row.want); !document.Same(got, want) {
			t.Errorf("%s\n%s\n%s", name, document.Compact(got), document.Compact(want))
		}
		if again := lowered(row.next, got, got); !document.Same(again, got) {
			t.Error(name, "is not the same over itself")
		}
	}
}

// The policy of the approved roots gives more than the earlier one, so choosing
// it takes nothing away.
func TestAWiderFilePolicyTakesNothingAway(t *testing.T) {
	wide := rich(t).With("computer.filePolicy", "approved-roots-v1")
	narrow := wide.With("computer.filePolicy", "")
	if got := lowered(narrow, wide, narrow); !document.Same(got, unbound(narrow)) {
		t.Errorf("wider\n%s", document.Compact(got))
	}
	if got := lowered(wide, narrow, wide); got.Text("computer.filePolicy") != "" {
		t.Errorf("narrower\n%s", document.Compact(got))
	}
}

func TestFewerCommandsReadsTheChoice(t *testing.T) {
	d := rich(t)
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
		if fewerCommands(d.With("computer.commands", row.before), d.With("computer.commands", row.after)) != row.fewer {
			t.Error(name)
		}
	}
}

func TestNothingIsHeldOnlyWithoutBoth(t *testing.T) {
	if !(HeldAccess{}).None() || (HeldAccess{Unknown: true}).None() || (HeldAccess{Reductions: []Reduction{{rich(t), rich(t)}}}).None() {
		t.Fatal("what is held is misjudged")
	}
}

func TestReduceCommandsRefusesAGrant(t *testing.T) {
	saved := rich(t).With("computer.commands", "none")
	proposed := saved.With("computer.commands", "verification").Without("setup.computer.verified")
	got, err := ReduceCommands(func(*document.Object) (*document.Object, error) { return proposed, nil })(saved)
	if err != domain.ErrAuthorityMoved || got != nil {
		t.Fatal("a wider choice changed the saved document", err)
	}
}

func TestFullWithdrawalSurvivesUncertainSave(t *testing.T) {
	before := rich(t).With("computer.commands", "full")
	for _, value := range []string{"none", "verification", "workspace"} {
		lower := before.With("computer.commands", value)
		withdrawal := Reduction{
			Before:  before,
			Lowered: lower,
		}
		if !OnlyTakes(before, lower) || !withdrawal.Takes(before) {
			t.Fatalf("unheld reduction to %s", value)
		}
		current, err := withdrawal.Over(before)
		if err != nil || current.Text("computer.commands") != value {
			t.Fatal(value, err)
		}
		saved := before.With("computer.commands", "none")
		current, err = withdrawal.Over(saved)
		if err != nil || current.Text("computer.commands") != "none" {
			t.Fatal("restored commands", value, err)
		}
	}
}

func TestSameOffPreservesEvidenceAndSupersedesEarlierGrants(t *testing.T) {
	saved := rich(t).With("computer.commands", "none").With("setup.computer.outcomeUnknown", true)
	same := func(d *document.Object) (*document.Object, error) { return d, nil }
	off, err := CommandConsent(same, true, nil)(saved)
	if err != nil || !document.Same(off, saved.With("revision", saved.Count("revision")+1).With("computer.commandGeneration", uint64(1))) {
		t.Fatal("Off changed the evidence", err)
	}
	for _, old := range []*uint64{nil, new(uint64(0))} {
		if result, err := CommandConsent(same, false, old)(off); err != domain.ErrAuthorityMoved || result != nil {
			t.Fatal(result, err)
		}
	}
}

func TestHeldAccessIsTheSameInAnyOrder(t *testing.T) {
	d := rich(t)
	read, none := Taken(d, refolded(d, "access", "read")), Taken(d, d.With("computer.commands", "none"))
	both := HeldAccess{Reductions: []Reduction{read, none}}
	if !both.Same(HeldAccess{Reductions: []Reduction{none, read}}) {
		t.Error("order counts")
	}
	for name, other := range map[string]HeldAccess{
		"fewer":   {Reductions: []Reduction{read}},
		"unknown": {Reductions: both.Reductions, Unknown: true},
		"nothing": {},
	} {
		if both.Same(other) || other.Same(both) {
			t.Error(name)
		}
	}
}
