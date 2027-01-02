package settings

import (
	"bytes"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/tests/support/documentfixture"
)

func TestNothingIsStaleInACurrentDocument(t *testing.T) {
	d := documentfixture.Rich(t)
	if unbound(d) != d || agent(d) != d || source(d) != d || Floored(d, 0) != d || Floored(d.With("nativeHosts.codex.taskSource", nil).With("nativeHosts.taskRoute", nil), 2).Count("nativeHosts.generation") != 2 {
		t.Fatal("a current record was withdrawn")
	}
	for name, step := range map[string]func() (*document.Object, error){
		"carried": func() (*document.Object, error) { return carried(d, d, false) },
		"stale":   func() (*document.Object, error) { return stale(d) },
	} {
		if next, err := step(); err != nil || next != d {
			t.Error(name, err)
		}
	}
}

func TestUnboundWithdrawsAVerificationByPathnameAlone(t *testing.T) {
	d := documentfixture.Rich(t)
	folder, _ := d.List("computer.workspaces")[0].(*document.Object)
	next := unbound(d.With("computer.workspaces", []any{folder.Without("rootIdentity")}))
	if next.Get("setup.computer.verified") != nil || next.Text("setup.computer.reachable") != "unknown" ||
		next.Text("setup.computer.needsAction") != "Verify Alpha again so Farol binds it to the folder you approved." {
		t.Fatalf("%s", document.Compact(next.At("setup.computer")))
	}
	if unbound(d.With("computer.workspaces", []any{})).Text("setup.computer.needsAction") != "Verify a folder." {
		t.Fatal("a folder that is gone")
	}
}

func TestUnboundReadsOnlyTheBinding(t *testing.T) {
	d := documentfixture.Rich(t)
	if odd := d.With("computer.name", false); unbound(odd) != odd {
		t.Fatal("an unrelated unreadable field withdrew a bound verification")
	}
	// A label may hold half of a surrogate pair. The guidance keeps it.
	label := object(t, `{"label":"A\ud800"}`).Text("label")
	folder, _ := d.List("computer.workspaces")[0].(*document.Object)
	next := unbound(d.With("computer.workspaces", []any{folder.With("label", label).Without("rootIdentity")}))
	if !bytes.Contains(document.File(next), []byte(`"Verify A\ud800 again`)) {
		t.Fatalf("%s", document.Compact(next.At("setup.computer")))
	}
}

func TestUnboundChangesOnlyTheVerificationFields(t *testing.T) {
	d := documentfixture.Rich(t).With("tasks", object(t, `{"other":[null,false]}`)).
		With("setup.computer.outcomeUnknown", true)
	w, _ := d.List("computer.workspaces")[0].(*document.Object)
	legacy := w.Without("rootIdentity").Without("accessCheck").Without("gitHistoryApproved")
	for _, folder := range []*document.Object{legacy, legacy.With("accessCheck", nil)} {
		before := d.With("computer.workspaces", []any{folder})
		want := before.With("setup.computer.reachable", "unknown").
			With("setup.computer.verified", nil).
			With("setup.computer.needsAction", "Verify Alpha again so Farol binds it to the folder you approved.")
		got := unbound(before)
		if !bytes.Equal(document.File(got), document.File(want)) || unbound(got) != got {
			t.Fatal("withdrawal changed other saved fields or withdrew twice")
		}
	}
}

func TestSourceThatOutlivedItsHostDropsItsRoute(t *testing.T) {
	d := documentfixture.Rich(t)
	for name, moved := range map[string]*document.Object{
		"another build":   d.With("nativeHosts.codex.taskSource.localVerification.buildId", "x"),
		"another version": d.With("nativeHosts.codex.version", "0.154.0"),
		"no local check":  d.With("nativeHosts.codex.localVerification", nil),
	} {
		next := source(moved)
		if next.Get("nativeHosts.codex.taskSource") != nil || next.Get("nativeHosts.taskRoute") != nil || next.Count("nativeHosts.generation") != 3 {
			t.Error(name, string(document.Compact(next.At("nativeHosts"))))
		}
	}
	// A generation that already moved is not moved again.
	if source(d.With("nativeHosts.generation", uint64(5))).Count("nativeHosts.generation") != 5 {
		t.Fatal("generation moved twice")
	}
}

func TestAnAgentProofFollowsItsEvidence(t *testing.T) {
	d := documentfixture.Rich(t)
	for name, row := range map[string]struct {
		document *document.Object
		needs    string
	}{
		"no live check":  {d.With("nativeHosts.codex.liveVerification", nil), "Run the live Codex host check first."},
		"folder unknown": {d.With("setup.computer.outcomeUnknown", true), "Run the native Agent lineage check."},
		"generation":     {d.With("computer.generation", uint64(5)), "Run the native Agent lineage check."},
	} {
		next := agent(row.document)
		if next.Get("nativeHosts.codex.agentVerification") != nil || next.Text("setup.verify.needsAction") != row.needs ||
			next.Text("setup.verify.reachable") != "unknown" {
			t.Error(name, string(document.Compact(next.At("setup.verify"))))
		}
	}
}

func TestAGenerationTheOwnerDidNotChooseCarriesTheRuntime(t *testing.T) {
	d := documentfixture.Rich(t)
	marked := d.With("computer.generation", uint64(5)).With("setup.computer.outcomeUnknown", true)
	next, err := carried(d, marked, false)
	if err != nil || next.Count("connectors.secureMcp.runtime.computerGeneration") != 5 {
		t.Fatal(err, string(document.Compact(next.At("connectors"))))
	}
	if next.Text("setup.connect.needsAction") == "" {
		t.Fatal("a ready runtime without its proofs waits for them")
	}
	// The owner's own choice does not carry: the runtime is stale and dropped.
	chosen := marked.With("computer.name", "Desk")
	if same, err := carried(d, chosen, false); err != nil || same != chosen {
		t.Fatal(err)
	}
	dropped, err := stale(chosen)
	if err != nil || dropped.Get("connectors.secureMcp.runtime") != nil {
		t.Fatal(err, string(document.Compact(dropped.At("connectors"))))
	}
	// Run the other way round, the runtime the connector still owes is lost.
	lost, err := stale(marked)
	if err != nil || lost.Get("connectors.secureMcp.runtime") != nil {
		t.Fatal("stale before carried keeps nothing", err)
	}
}

func TestStatingNoHistoryIsAChangeOfThePublishedApproval(t *testing.T) {
	d := documentfixture.Rich(t)
	folder, _ := d.List("computer.workspaces")[0].(*document.Object)
	unstated := d.With("computer.workspaces", []any{folder.Without("gitHistoryApproved")})
	stated := d.With("computer.workspaces", []any{folder.With("gitHistoryApproved", false)})
	for name, row := range map[string]struct {
		a    *document.Object
		b    *document.Object
		same bool
	}{
		"itself":        {d, d, true},
		"a rename":      {d, d.With("general", document.New()), true},
		"stated no":     {unstated, stated, false},
		"policy":        {d, d.With("computer.commands", "none"), false},
		"unchecked too": {d, d.With("setup.computer.verified", nil), false},
	} {
		same, err := SameApproval(row.a, row.b)
		if err != nil || same != row.same {
			t.Error(name, same, err)
		}
	}
}

func TestAMarkThatChangesTheApprovalMovesTheGeneration(t *testing.T) {
	d := documentfixture.Rich(t)
	marked, err := Marked(d, d.With("setup.computer.outcomeUnknown", true))
	if err != nil || marked.Count("computer.generation") != 5 {
		t.Fatal(err, marked.Count("computer.generation"))
	}
	folder, _ := marked.List("computer.workspaces")[0].(*document.Object)
	if folder.Count("accessCheck.computerGeneration") != 5 {
		t.Fatal("the current folder check moves with it")
	}
	quiet := d.With("computer.commands", "none")
	if same, err := Marked(quiet, quiet.With("setup.computer.visited", false)); err != nil || same.Count("computer.generation") != 4 {
		t.Fatal("an unchanged approval keeps its generation", err)
	}
}

func TestMarkedMovesOnlyCurrentCheckGenerations(t *testing.T) {
	d := documentfixture.Rich(t).With("tasks", object(t, `{"other":[null,false]}`))
	w, _ := d.List("computer.workspaces")[0].(*document.Object)
	current := w.With("accessCheck.checkId", "00000000-0000-4000-8000-000000000004").With("accessCheck.writableByOthers", true)
	stale := w.With("accessCheck.computerGeneration", uint64(3))
	absent := w.With("workspaceId", "00000000-0000-4000-8000-000000000005").Without("accessCheck").Without("gitHistoryApproved")
	cleared := w.With("workspaceId", "00000000-0000-4000-8000-000000000006").With("accessCheck", nil).With("gitHistoryApproved", false)
	// Even a manually repeated ID must not move evidence to a different row.
	before, err := document.Parse(d.With("computer.workspaces", []any{stale, current, absent, cleared}))
	if err != nil {
		t.Fatal(err)
	}
	current, _ = before.List("computer.workspaces")[1].(*document.Object)
	marked := before.With("setup.computer.outcomeUnknown", true)
	want := marked.With("computer.generation", uint64(5)).With("computer.workspaces", []any{
		stale, current.With("accessCheck.computerGeneration", uint64(5)), absent, cleared,
	})
	got, err := Marked(before, marked)
	if err != nil || !bytes.Equal(document.File(got), document.File(want)) {
		t.Fatal("the mark changed more than current folder generations", err)
	}
	if folder, _ := before.List("computer.workspaces")[1].(*document.Object); folder.Count("accessCheck.computerGeneration") != 4 {
		t.Fatal("the document it was given changed")
	}
}

// A publication gives Task beside the approval the route, and the verification
// and the read the route stands on.
func TestCoversCountsWhatTaskIsGiven(t *testing.T) {
	d := documentfixture.Rich(t)
	bare := d.With("nativeHosts.taskRoute", nil)
	// Without commands no verification is Shell's evidence: the approval of
	// these stays the same.
	plain := d.With("computer.commands", "none")
	for name, row := range map[string]struct {
		a    *document.Object
		b    *document.Object
		want bool
	}{
		"the same":                {d, d, true},
		"no route to give":        {d, bare, true},
		"a route gone":            {bare, d, false},
		"another route":           {d.With("nativeHosts.taskRoute.projectId", "x"), d, false},
		"a verification gone":     {plain.With("setup.computer.verified", nil), plain, false},
		"another folder verified": {plain.With("setup.computer.verified.workspaceId", "x"), plain, false},
		"a renewed verification":  {plain.With("setup.computer.verified.verifiedAt", "x"), plain, true},
		"a mark":                  {plain.With("setup.computer.outcomeUnknown", true), plain, false},
		"unreachable":             {plain.With("setup.computer.reachable", "unknown"), plain, false},
	} {
		if got := Covers(row.a, row.b); got != row.want {
			t.Error(name, got)
		}
	}
}
