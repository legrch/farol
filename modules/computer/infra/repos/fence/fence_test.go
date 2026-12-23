//go:build darwin || linux

package fence

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	domain "github.com/legrch/farol/modules/computer/domain/fence"
)

func fixture(t *testing.T) *Repo {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(root, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	repo, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func put(t *testing.T, path, text string, mode fs.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestNewTakesAnAbsoluteRootAndTouchesNothing(t *testing.T) {
	for _, root := range []string{"", "relative", "/a\x00b"} {
		if _, err := New(root); !errors.Is(err, domain.ErrRoot) {
			t.Errorf("%q: %v", root, err)
		}
	}
	root := t.TempDir()
	if _, err := New(root); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestAnAbsentDirectoryHasNoEntries(t *testing.T) {
	repo := fixture(t)
	names, present, err := repo.Entries()
	if err != nil || present || len(names) != 0 {
		t.Fatal(names, present, err)
	}
	if removed, err := repo.Remove("x"); removed || err != nil {
		t.Fatal(removed, err)
	}
	if found, err := repo.Exists("x"); found || err != nil {
		t.Fatal(found, err)
	}
}

func TestEntriesAreReachedThroughTheDirectoryItself(t *testing.T) {
	repo := fixture(t)
	elsewhere := fixture(t)
	if err := os.Mkdir(repo.directory, 0o700); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(repo.directory, "b"), "", 0o600)
	put(t, filepath.Join(repo.directory, "a"), "", 0o644)
	names, present, err := repo.Entries()
	if err != nil || !present || !slices.Equal(names, []string{"a", "b"}) {
		t.Fatal(names, present, err)
	}
	if err := repo.Private("a"); !errors.Is(err, domain.ErrLock) {
		t.Fatal(err)
	}
	if err := repo.Private("b"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(repo.directory, elsewhere.directory); err != nil {
		t.Fatal(err)
	}
	if _, _, err := elsewhere.Entries(); err == nil {
		t.Fatal("listed through a link")
	}
	if removed, err := elsewhere.Remove("b"); removed || err == nil {
		t.Fatal("removed through a link")
	}
	if err := repo.Rename("b", "c"); err != nil {
		t.Fatal(err)
	}
	if found, err := repo.Exists("c"); !found || err != nil {
		t.Fatal(found, err)
	}
	if err := repo.Sync(); err != nil {
		t.Fatal(err)
	}
	if removed, err := repo.Remove("c"); !removed || err != nil {
		t.Fatal(removed, err)
	}
}
