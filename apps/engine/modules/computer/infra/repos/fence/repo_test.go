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
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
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
	files, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	return files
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
		if _, err := New(root); !errors.Is(err, domain.ErrFenceRoot) {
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
	files := fixture(t)
	entries, err := files.ListEntries()
	if err != nil || entries.Present || len(entries.Names) != 0 {
		t.Fatal(entries, err)
	}
	if removed, err := files.RemoveEntry("x"); removed || err != nil {
		t.Fatal(removed, err)
	}
	if found, err := files.HasEntry("x"); found || err != nil {
		t.Fatal(found, err)
	}
}

func TestEntriesAreReachedThroughTheDirectoryItself(t *testing.T) {
	files := fixture(t)
	elsewhere := fixture(t)
	if err := os.Mkdir(files.directory, 0o700); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(files.directory, "b"), "", 0o600)
	put(t, filepath.Join(files.directory, "a"), "", 0o644)
	entries, err := files.ListEntries()
	if err != nil || !entries.Present || !slices.Equal(entries.Names, []string{"a", "b"}) {
		t.Fatal(entries, err)
	}
	if err := files.CheckEntry("a"); !errors.Is(err, domain.ErrFenceLock) {
		t.Fatal(err)
	}
	if err := files.CheckEntry("b"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(files.directory, elsewhere.directory); err != nil {
		t.Fatal(err)
	}
	if _, err := elsewhere.ListEntries(); err == nil {
		t.Fatal("listed through a link")
	}
	if removed, err := elsewhere.RemoveEntry("b"); removed || err == nil {
		t.Fatal("removed through a link")
	}
	if err := files.RenameEntry(repoport.RenameEntryParams{
		From: "b",
		To:   "c",
	}); err != nil {
		t.Fatal(err)
	}
	if found, err := files.HasEntry("c"); !found || err != nil {
		t.Fatal(found, err)
	}
	if err := files.SyncEntries(); err != nil {
		t.Fatal(err)
	}
	if removed, err := files.RemoveEntry("c"); !removed || err != nil {
		t.Fatal(removed, err)
	}
}

// unclosable makes the files's directory report that it could not be closed,
// after it closed it.
func unclosable(r *Repo) error {
	failed := errors.New("close")
	r.close = func(fd int) error { return errors.Join(unix.Close(fd), failed) }
	return failed
}

// A change that reached the directory is unknown whatever fails after it, the
// closing of the directory included: a caller cannot make it a refusal.
func TestAChangeWhoseDirectoryCannotBeClosedIsUnknown(t *testing.T) {
	record := fence.Record{
		Operation: fence.Operation{
			ID:   "op",
			Task: "task",
		},
		RaisedAt: "2026-01-01T00:00:00.000Z",
	}
	for name, test := range map[string]struct {
		change func(*Repo) error
		left   func(*Repo) string
		gone   bool
	}{
		"write": {change: func(r *Repo) error { return r.WriteRecord(record) },
			left: func(r *Repo) string { return fence.Name("op") }},
		"rename": {change: func(r *Repo) error {
			return r.RenameEntry(repoport.RenameEntryParams{
				From: "there",
				To:   "moved",
			})
		},
			left: func(*Repo) string { return "moved" }},
		"remove": {
			change: func(r *Repo) error {
				removed, err := r.RemoveEntry("there")
				if !removed {
					t.Error("the removal was not reported")
				}
				return err
			},
			left: func(*Repo) string { return "there" },
			gone: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			files := fixture(t)
			if err := os.Mkdir(files.directory, 0o700); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(files.directory, "there"), "x", 0o600)
			failed := unclosable(files)
			if err := test.change(files); !errors.Is(err, failed) || failure.Of(fence.Refused(err)) != failure.Unknown {
				t.Fatal(err)
			}
			_, err := os.Lstat(filepath.Join(files.directory, test.left(files)))
			if test.gone != errors.Is(err, fs.ErrNotExist) {
				t.Fatal("the change is not on the disk", err)
			}
		})
	}
}
