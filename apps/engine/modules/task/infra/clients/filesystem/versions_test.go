//go:build unix

package filesystem

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestVersionsListsOneDirectory(t *testing.T) {
	root, file := scratch(t)
	var files Executables
	if got := files.Versions(root); !slices.Equal(got, []string{"codex"}) {
		t.Fatal(got)
	}
	if files.Versions(file) != nil || files.Versions(filepath.Join(root, "missing")) != nil {
		t.Fatal("unlisted directory answered names")
	}
}
