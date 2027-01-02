package filesystem

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCanonicalFollowsLinks(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file, link := filepath.Join(directory, "codex"), filepath.Join(directory, "link")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		link:                             file,
		file:                             file,
		filepath.Join(directory, "none"): "",
		"codex":                          "",
	} {
		if got := (Codex{}).Canonical(t.Context(), path); got != want {
			t.Error(path, got)
		}
	}
}
