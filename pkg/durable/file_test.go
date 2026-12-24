//go:build darwin || linux

package durable

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func held(t *testing.T) (int, string) {
	t.Helper()
	root := t.TempDir()
	dir, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(dir) })
	return dir, root
}

func TestCreateMakesAPrivateFileWhateverTheMask(t *testing.T) {
	dir, root := held(t)
	mask := unix.Umask(0o277)
	file, err := Create(dir, "new")
	unix.Umask(mask)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(file, []byte("content"), file.Sync); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(filepath.Join(root, "new"))
	if err != nil || info.Mode() != 0o600 {
		t.Fatal(info.Mode(), err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "new")); err != nil || string(data) != "content" {
		t.Fatal(string(data), err)
	}
}

// A name that is taken keeps what is there, a link included.
func TestCreateTakesNoTakenName(t *testing.T) {
	dir, root := held(t)
	elsewhere := filepath.Join(root, "elsewhere")
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"file", "link"} {
		if file, err := Create(dir, name); file != nil || !errors.Is(err, unix.EEXIST) {
			t.Fatal(name, file, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(root, "file")); err != nil || string(data) != "kept" {
		t.Fatal(string(data), err)
	}
	if _, err := os.Lstat(elsewhere); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the link was followed", err)
	}
	if file, err := Create(-1, "file"); file != nil || err == nil {
		t.Fatal("a descriptor that holds nothing", err)
	}
}
