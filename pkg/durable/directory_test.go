//go:build darwin || linux

package durable

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestDirectorySyncsOnlyADirectory(t *testing.T) {
	root := t.TempDir()
	if err := Directory(root); err != nil {
		t.Fatal(err)
	}
	file, link := filepath.Join(root, "file"), filepath.Join(root, "link")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, link} {
		if Directory(path) == nil {
			t.Fatal(path, "was taken for a directory")
		}
	}
	if err := Directory(filepath.Join(root, "absent")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}
