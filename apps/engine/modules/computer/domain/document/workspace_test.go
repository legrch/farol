package document

import (
	"testing"
)

func TestFolderRules(t *testing.T) {
	folder := New(Pair{"workspaceId", firstComputer}, Pair{"root", "/a/b"}, Pair{"label", " b "},
		Pair{"access", "read"}, Pair{"excludedPaths", []any{"/a/b/c"}})
	out, _, ok := workspace(folder, true)
	if !ok || out.(*Object).Text("label") != "b" {
		t.Fatal("a folder with an exclusion below it")
	}
	for name, other := range map[string]*Object{
		"the root itself":   folder.With("excludedPaths", []any{"/a/b"}),
		"outside":           folder.With("excludedPaths", []any{"/a/bc"}),
		"twice":             folder.With("excludedPaths", []any{"/a/b/c", "/a/b/c"}),
		"parent component":  folder.With("root", "/a/b/.."),
		"trailing slash":    folder.With("root", "/a/b/"),
		"relative":          folder.With("root", "a/b"),
		"another's journal": folder.With("continuity", New()),
	} {
		if _, _, ok := workspace(other, true); ok {
			t.Error(name)
		}
	}
}
