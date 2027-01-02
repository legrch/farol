//go:build unix

package filesystem

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestEntryDoesNotFollowTheName(t *testing.T) {
	root, file := scratch(t)
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(root, "missing"), link); err != nil {
		t.Fatal(err)
	}
	var files Client
	for name, want := range map[string]codex.Entry{
		file:                           codex.Named,
		link:                           codex.Named,
		root:                           codex.Other,
		filepath.Join(root, "missing"): codex.Absent,
		filepath.Join(file, "under"):   codex.Absent,
	} {
		if got := files.Entry(name); got != want {
			t.Error(name, got)
		}
	}
}
