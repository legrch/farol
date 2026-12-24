//go:build darwin || linux

package fence

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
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

// unclosable makes the repo's directory report that it could not be closed,
// after it closed it.
func unclosable(r *Repo) error {
	failed := errors.New("close")
	r.close = func(fd int) error { return errors.Join(unix.Close(fd), failed) }
	return failed
}

// A change that reached the directory is unknown whatever fails after it, the
// closing of the directory included: a caller cannot make it a refusal.
func TestAChangeWhoseDirectoryCannotBeClosedIsUnknown(t *testing.T) {
	record := domain.Record{Operation: domain.Operation{ID: "op", Task: "task"}, RaisedAt: "2026-01-01T00:00:00.000Z"}
	for name, test := range map[string]struct {
		change func(*Repo) error
		left   func(*Repo) string
		gone   bool
	}{
		"write": {change: func(r *Repo) error { return r.Write(record) },
			left: func(r *Repo) string { return domain.Name("op") }},
		"reserve": {change: func(r *Repo) error { return r.Reserve("shell-x", "x") },
			left: func(*Repo) string { return "shell-x" }},
		"rename": {change: func(r *Repo) error { return r.Rename("there", "moved") },
			left: func(*Repo) string { return "moved" }},
		"remove": {change: func(r *Repo) error {
			removed, err := r.Remove("there")
			if !removed {
				t.Error("the removal was not reported")
			}
			return err
		}, left: func(*Repo) string { return "there" }, gone: true},
	} {
		t.Run(name, func(t *testing.T) {
			repo := fixture(t)
			if err := os.Mkdir(repo.directory, 0o700); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(repo.directory, "there"), "x", 0o600)
			failed := unclosable(repo)
			if err := test.change(repo); !errors.Is(err, failed) || failure.Of(domain.Refused(err)) != failure.Unknown {
				t.Fatal(err)
			}
			_, err := os.Lstat(filepath.Join(repo.directory, test.left(repo)))
			if test.gone != errors.Is(err, fs.ErrNotExist) {
				t.Fatal("the change is not on the disk", err)
			}
		})
	}
}
