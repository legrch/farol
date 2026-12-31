//go:build unix

package filesystem

import (
	"os"
	"path/filepath"
	"testing"
)

// scratch is a canonical private directory with one executable file in it.
func scratch(t *testing.T) (string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "codex")
	if err := os.WriteFile(file, []byte("bytes"), 0o700); err != nil {
		t.Fatal(err)
	}
	return root, file
}
