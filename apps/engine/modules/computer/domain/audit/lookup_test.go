package audit

import (
	"strings"
	"testing"
)

func TestOnlyAVersionedIdentifierAndADigestAreTaken(t *testing.T) {
	if !RequestID("11111111-2222-4333-8444-555555555555") || !RequestID("11111111-2222-4333-B444-AAAAAAAAAAAA") || RequestID("x") || RequestID("11111111-2222-0333-8444-555555555555") {
		t.Fatal("request id")
	}
	if !Binding(strings.Repeat("a", 64)) || Binding(strings.Repeat("A", 64)) || Binding("") {
		t.Fatal("binding")
	}
}

func TestALookupNeedsOneLabelAndAStorablePath(t *testing.T) {
	labels := []Label{{"ws", "Project"}}
	if identity, ok := Workspace(labels, "ws", "a/b"); !ok || identity != Identity("ws") {
		t.Fatal("refused")
	}
	for _, path := range []string{"../a", "/a", "a\u0007", strings.Repeat("a", 4097)} {
		if _, ok := Workspace(labels, "ws", path); ok {
			t.Errorf("%.20q accepted", path)
		}
	}
	if _, ok := Workspace(labels, "other", "a"); ok {
		t.Fatal("unknown workspace")
	}
}

func TestOnlyTheSameReadWithADiagnosticIsFound(t *testing.T) {
	request, identity, path := "r", "i", "p"
	entry := Entry{
		Source:         "ChatGPT",
		Kind:           "computer_workspace_read",
		RequestID:      &request,
		ReadDiagnostic: &Diagnostic{},
		Target: Target{
			WorkspaceIdentity: &identity,
			RelativePath:      &path,
		},
	}
	other, bare, foreign := entry, entry, entry
	foreign.Source = "Claude"
	other.Kind = "computer_workspace_list"
	bare.ReadDiagnostic = nil
	if got := Diagnosed([]Entry{entry, other, bare, foreign}, ChatGPT, "r", "i", "p"); len(got) != 1 {
		t.Fatal(len(got))
	}
	for _, c := range [][3]string{{"x", "i", "p"}, {"r", "x", "p"}, {"r", "i", "x"}} {
		if len(Diagnosed([]Entry{entry}, ChatGPT, c[0], c[1], c[2])) != 0 {
			t.Errorf("%v found", c)
		}
	}
}
