//go:build unix

package verification

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestOpenFolder(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "folder")
	if err := os.Mkdir(path, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	f, err := openFolder(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer f.close()
	for given, want := range map[string]error{filepath.Join(home, "none"): unix.ENOENT, filepath.Join(home, "link/folder"): errForeign, filepath.Join(home, "link"): errForeign} {
		if _, err := openFolder(given, false); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", given, err, want)
		}
	}
	if _, err := openFolder(path, true); !errors.Is(err, errForeign) {
		t.Errorf("a mode that is not 0700: %v", err)
	}
	if err := unchanged(f); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := unchanged(f); !errors.Is(err, errChanged) {
		t.Errorf("gone: %v", err)
	}
	if err := os.Mkdir(path, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := unchanged(f); !errors.Is(err, errChanged) {
		t.Errorf("another one: %v", err)
	}
}

func TestRemoveLeavesAFolderThatTookTheName(t *testing.T) {
	b := newBench(t, []byte("archive"), wrote, "")
	x := b.begin(t)
	if err := os.Rename(x.path, x.path+".old"); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(x.path, "foreign"), []byte("foreign"))
	if err := x.Remove(); err == nil {
		t.Fatal("removed")
	}
	if _, err := os.Stat(filepath.Join(x.path, "foreign")); err != nil {
		t.Error(err)
	}
}
