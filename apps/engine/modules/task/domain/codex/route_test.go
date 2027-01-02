package codex

import (
	"slices"
	"strings"
	"testing"
)

func TestRootsOfAProjectAreItsOwnAlone(t *testing.T) {
	listed := []Project{{"a", []string{"/one", "/two", "/two", "/shared"}}, {"b", []string{"/shared"}}, {"c", nil}}
	for id, want := range map[string][]string{
		"a": {"/one"},
		"b": {},
		"c": nil,
		"d": nil,
	} {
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
	if got := RefuseRoute(ProjectCatalogue); got.Code != RouteRefused || got.Detail != ProjectCatalogue {
		t.Error(got)
	}
}

func TestProjectAddressableIsWhatAClientAccepts(t *testing.T) {
	for id, want := range map[string]bool{
		"a":                      true,
		"A-z_09":                 true,
		strings.Repeat("a", 120): true,
		"":                       false,
		strings.Repeat("a", 121): false,
		"a.b":                    false,
		"a b":                    false,
		"a/b":                    false,
		"é":                      false,
	} {
		if (Project{ID: id}).Addressable() != want {
			t.Error(id)
		}
	}
}
