package mutation

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMoveAsideNeverReplacesAFile(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	write(t, filepath.Join(from, "stage"), []byte("new"), 0600)
	write(t, filepath.Join(to, "stage"), []byte("kept"), 0600)
	open := func(path string) int {
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = unix.Close(fd) })
		return fd
	}
	// The temporary directory may be reached through a link.
	from, err := filepath.EvalSymlinks(from)
	if err != nil {
		t.Fatal(err)
	}
	if to, err = filepath.EvalSymlinks(to); err != nil {
		t.Fatal(err)
	}
	source, target := open(from), open(to)
	if moveAside(source, "stage", target) == nil {
		t.Fatal("an occupied name was replaced")
	}
	if got, err := os.ReadFile(filepath.Join(to, "stage")); err != nil || string(got) != "kept" {
		t.Fatalf("%q %v", got, err)
	}
	if err := os.Remove(filepath.Join(to, "stage")); err != nil {
		t.Fatal(err)
	}
	if err := moveAside(source, "stage", target); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(to, "stage")); err != nil || string(got) != "new" {
		t.Fatalf("%q %v", got, err)
	}
}
