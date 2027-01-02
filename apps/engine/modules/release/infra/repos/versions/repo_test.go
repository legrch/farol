//go:build darwin || linux

package versions

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		err = os.WriteFile(path, []byte(content), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func holds(t *testing.T, path, content string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != content {
		t.Fatal(path, string(got), err)
	}
}

func absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(path, "is still there", err)
	}
}

// profileFolder is a disposable profile folder. Its folders are writable again
// before the test's directory is removed.
func profileFolder(t *testing.T) string {
	t.Helper()
	profile := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.WalkDir(profile, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	return profile
}

func sealed(t *testing.T, mode fs.FileMode, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRemoveOldRemovesTheWholeFolderAndNothingElse(t *testing.T) {
	profile, outside := profileFolder(t), t.TempDir()
	old := filepath.Join(profile, folder)
	app := filepath.Join(old, "installed-execution", "abc", "Farol.app", "Contents")
	write(t, filepath.Join(app, "MacOS", "Farol"), "binary")
	write(t, filepath.Join(app, "Locked", "Deeper", "file"), "sealed")
	write(t, filepath.Join(old, "installed-execution", "def", "file"), "staged")
	write(t, filepath.Join(old, "adopted-baseline.json"), "{}")
	write(t, filepath.Join(old, "staged", "file"), "staged")
	write(t, filepath.Join(outside, "file"), "outside")
	siblings := []string{"farol-state", "farol-private", "Partitions"}
	for _, sibling := range siblings {
		write(t, filepath.Join(profile, sibling, "file"), sibling)
	}
	// Links to a file, to a folder and to a sibling stay links that are removed.
	for name, target := range map[string]string{
		filepath.Join(app, "link"):              filepath.Join(outside, "file"),
		filepath.Join(old, "folder-link"):       outside,
		filepath.Join(old, "installed-sibling"): filepath.Join("..", "farol-state"),
	} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	locked := filepath.Join(app, "Locked")
	sealed(t, 0o500, filepath.Join(locked, "Deeper"), locked, filepath.Dir(app))
	// A folder like this keeps its entries from a plain removal.
	if os.Geteuid() != 0 && os.RemoveAll(filepath.Join(locked, "Deeper")) == nil {
		t.Fatal("a sealed folder was removed without permission")
	}
	sealed(t, 0o000, filepath.Join(old, "staged"))
	sealed(t, 0o500, old)

	if err := New(profile).RemoveOld(context.Background()); err != nil {
		t.Fatal(err)
	}
	absent(t, old)
	holds(t, filepath.Join(outside, "file"), "outside")
	for _, sibling := range siblings {
		holds(t, filepath.Join(profile, sibling, "file"), sibling)
	}
}

func TestRemoveOldIsDoneWithoutTheFolder(t *testing.T) {
	profile := profileFolder(t)
	write(t, filepath.Join(profile, "farol-state", "file"), "state")
	if err := New(profile).RemoveOld(context.Background()); err != nil {
		t.Fatal(err)
	}
	holds(t, filepath.Join(profile, "farol-state", "file"), "state")
}

func TestRemoveOldLeavesALinkAndWhatItLeadsTo(t *testing.T) {
	for _, target := range []string{"outside", "sibling"} {
		profile := profileFolder(t)
		kept := t.TempDir()
		if target == "sibling" {
			kept = filepath.Join(profile, "farol-state")
		}
		write(t, filepath.Join(kept, "file"), "kept")
		if err := os.Symlink(kept, filepath.Join(profile, folder)); err != nil {
			t.Fatal(err)
		}
		if err := New(profile).RemoveOld(context.Background()); !errors.Is(err, domain.ErrNotFolder) {
			t.Fatal(target, err)
		}
		holds(t, filepath.Join(kept, "file"), "kept")
		if _, err := os.Lstat(filepath.Join(profile, folder)); err != nil {
			t.Fatal(target, err)
		}
	}
}

func TestRemoveOldLeavesAFileOfThatName(t *testing.T) {
	profile := profileFolder(t)
	write(t, filepath.Join(profile, folder), "file")
	if err := New(profile).RemoveOld(context.Background()); !errors.Is(err, domain.ErrNotFolder) {
		t.Fatal(err)
	}
	holds(t, filepath.Join(profile, folder), "file")
}

// ending is a context that ends after it was asked a number of times.
type ending struct {
	context.Context
	left int
}

func (e *ending) Err() error {
	if e.left == 0 {
		return context.Canceled
	}
	e.left--
	return nil
}

func TestRemoveOldStopsBetweenTwoEntriesAndTheNextCallFinishes(t *testing.T) {
	profile := profileFolder(t)
	versions := filepath.Join(profile, folder, "installed-execution")
	for _, version := range []string{"a", "b", "c"} {
		write(t, filepath.Join(versions, version, "file"), version)
	}
	// One ask before the folder of the versions and one before the first of them.
	err := New(profile).RemoveOld(&ending{
		Context: context.Background(),
		left:    2,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	left, err := os.ReadDir(versions)
	if err != nil || len(left) != 2 {
		t.Fatal(len(left), err)
	}
	if err := New(profile).RemoveOld(context.Background()); err != nil {
		t.Fatal(err)
	}
	absent(t, filepath.Join(profile, folder))
}
