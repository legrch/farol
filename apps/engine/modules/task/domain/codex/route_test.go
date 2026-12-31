package codex

import (
	"slices"
	"strings"
	"testing"
)

func TestChoiceNamesAFolderAndWhatToFollow(t *testing.T) {
	const id, thread = "00000000-0000-4000-8000-000000000003", "0E4b2463-5506-47d5-a1a0-b4b84e941301"
	good := Choice{WorkspaceID: id, ProjectID: id, ThreadID: thread, TurnID: "turn_1", Sandbox: ReadOnly}
	for name, tc := range map[string]struct {
		change func(*Choice)
		want   bool
	}{
		"everything":            {func(*Choice) {}, true},
		"a project":             {func(c *Choice) { c.ThreadID, c.TurnID = "", "" }, true},
		"a thread":              {func(c *Choice) { c.ProjectID, c.TurnID = "", "" }, true},
		"writing":               {func(c *Choice) { c.Sandbox = WorkspaceWrite }, true},
		"nothing to follow":     {func(c *Choice) { c.ProjectID, c.ThreadID, c.TurnID = "", "", "" }, false},
		"a turn of no thread":   {func(c *Choice) { c.ThreadID = "" }, false},
		"no folder":             {func(c *Choice) { c.WorkspaceID = "" }, false},
		"another project shape": {func(c *Choice) { c.ProjectID = "project" }, false},
		"another thread shape":  {func(c *Choice) { c.ThreadID = "thread" }, false},
		"another turn shape":    {func(c *Choice) { c.TurnID = "a b" }, false},
		"another sandbox":       {func(c *Choice) { c.Sandbox = "danger-full-access" }, false},
	} {
		choice := good
		if tc.change(&choice); choice.Valid() != tc.want {
			t.Error(name)
		}
	}
}

func TestRootsOfAProjectAreItsOwnAlone(t *testing.T) {
	listed := []Project{{"a", []string{"/one", "/two", "/two", "/shared"}}, {"b", []string{"/shared"}}, {"c", nil}}
	for id, want := range map[string][]string{"a": {"/one"}, "b": {}, "c": nil, "d": nil} {
		if got := RootsOf(listed, id); !slices.Equal(got, want) {
			t.Error(id, got)
		}
	}
	twice := []Project{{"a", []string{"/one"}}, {"a", []string{"/one"}}}
	if got := RootsOf(twice, "a"); len(got) != 0 {
		t.Error("a root listed twice was taken: ", got)
	}
}

func TestRouteWords(t *testing.T) {
	if got := ControlSocket("/home/.codex"); got != "/home/.codex/app-server-control/app-server-control.sock" {
		t.Error(got)
	}
	if got := RefuseRoute(GitIdentity); got.Code != RouteRefused || got.Detail != GitIdentity {
		t.Error(got)
	}
	if !SavedProject("00000000-0000-4000-8000-000000000003") || SavedProject("project") {
		t.Error("project identifiers")
	}
}

func TestProjectAddressableIsWhatAClientAccepts(t *testing.T) {
	for id, want := range map[string]bool{
		"a": true, "A-z_09": true, strings.Repeat("a", 120): true,
		"": false, strings.Repeat("a", 121): false, "a.b": false, "a b": false, "a/b": false, "é": false,
	} {
		if (Project{ID: id}).Addressable() != want {
			t.Error(id)
		}
	}
}
