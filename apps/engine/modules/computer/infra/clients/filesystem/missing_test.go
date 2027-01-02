package filesystem

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Only a path with no file is missing: whatever else hides it says nothing.
func TestOnlyAPathWithoutAFileIsMissing(t *testing.T) {
	directory := t.TempDir()
	file := filepath.Join(directory, "codex")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	loop := filepath.Join(directory, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(directory, "broken")
	if err := os.Symlink(filepath.Join(directory, "none"), broken); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		file:                             false,
		directory:                        false,
		loop:                             false,
		"codex":                          false,
		"":                               false,
		filepath.Join(directory, "none"): true,
		filepath.Join(file, "below"):     true,
		broken:                           true,
	} {
		if got := (Codex{}).Missing(t.Context(), path); got != want {
			t.Error(path, got)
		}
	}
	denied := Codex{resolve: func(string) (string, error) {
		return "", &os.PathError{
			Op:   "lstat",
			Path: "/c",
			Err:  syscall.EACCES,
		}
	}}
	if denied.Missing(t.Context(), "/c") {
		t.Error("a file nobody may look at is missing")
	}
}
