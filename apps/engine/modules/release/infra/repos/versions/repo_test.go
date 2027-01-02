//go:build darwin || linux

package versions

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// direct opens a folder by its path. The tests of the replaced profile use the
// qualified profile instead.
type direct struct {
	opened int
}

func (d *direct) Open(path string) (*os.File, error) {
	d.opened++
	return os.Open(path)
}

func over(selected string) *Repo {
	return New(&direct{}, selected)
}

// snapshot is every entry below root with its mode and content.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	entries := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var content []byte
		switch {
		case info.Mode().IsRegular():
			content, err = os.ReadFile(path)
		case info.Mode()&fs.ModeSymlink != 0:
			var target string
			target, err = os.Readlink(path)
			content = []byte(target)
		}
		entries[path] = info.Mode().String() + " " + string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func unchanged(t *testing.T, root string, before map[string]string) {
	t.Helper()
	if after := snapshot(t, root); !maps.Equal(before, after) {
		t.Fatal("changed", before, after)
	}
}

// opened is a descriptor of the folder path, closed with the test.
func opened(t *testing.T, path string) (fd int, device uint64) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		t.Fatal(err)
	}
	return int(file.Fd()), uint64(stat.Dev)
}

func looked(t *testing.T, parent int, name string) unix.Stat_t {
	t.Helper()
	found, err := look(parent, name)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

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
	selected := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.WalkDir(selected, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	return selected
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
	selected, outside := profileFolder(t), t.TempDir()
	old := filepath.Join(selected, folder)
	app := filepath.Join(old, "installed-execution", "abc", "Farol.app", "Contents")
	write(t, filepath.Join(app, "MacOS", "Farol"), "binary")
	write(t, filepath.Join(app, "Locked", "Deeper", "file"), "sealed")
	write(t, filepath.Join(old, "installed-execution", "def", "file"), "staged")
	write(t, filepath.Join(old, "adopted-baseline.json"), "{}")
	write(t, filepath.Join(old, "staged", "file"), "staged")
	write(t, filepath.Join(outside, "file"), "outside")
	siblings := []string{"farol-state", "farol-private", "Partitions"}
	for _, sibling := range siblings {
		write(t, filepath.Join(selected, sibling, "file"), sibling)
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
	sealed(t, 0o500, filepath.Join(old, "staged"), old)

	source := &direct{}
	repo := New(source, selected)
	if source.opened != 0 {
		t.Fatal("opened before the removal")
	}
	if err := repo.RemoveOld(context.Background()); err != nil {
		t.Fatal(err)
	}
	if source.opened != 1 {
		t.Fatal("the profile was opened", source.opened, "times")
	}
	absent(t, old)
	holds(t, filepath.Join(outside, "file"), "outside")
	for _, sibling := range siblings {
		holds(t, filepath.Join(selected, sibling, "file"), sibling)
	}
}

func TestRemoveOldIsDoneWithoutTheFolder(t *testing.T) {
	selected := profileFolder(t)
	write(t, filepath.Join(selected, "farol-state", "file"), "state")
	if err := over(selected).RemoveOld(context.Background()); err != nil {
		t.Fatal(err)
	}
	holds(t, filepath.Join(selected, "farol-state", "file"), "state")
}

func TestRemoveOldLeavesALinkAndWhatItLeadsTo(t *testing.T) {
	for _, target := range []string{"outside", "sibling"} {
		selected := profileFolder(t)
		kept := t.TempDir()
		if target == "sibling" {
			kept = filepath.Join(selected, "farol-state")
		}
		write(t, filepath.Join(kept, "file"), "kept")
		if err := os.Symlink(kept, filepath.Join(selected, folder)); err != nil {
			t.Fatal(err)
		}
		if err := over(selected).RemoveOld(context.Background()); !errors.Is(err, domain.ErrNotFolder) {
			t.Fatal(target, err)
		}
		holds(t, filepath.Join(kept, "file"), "kept")
		if _, err := os.Lstat(filepath.Join(selected, folder)); err != nil {
			t.Fatal(target, err)
		}
	}
}

func TestRemoveOldLeavesAFileOfThatName(t *testing.T) {
	selected := profileFolder(t)
	write(t, filepath.Join(selected, folder), "file")
	if err := over(selected).RemoveOld(context.Background()); !errors.Is(err, domain.ErrNotFolder) {
		t.Fatal(err)
	}
	holds(t, filepath.Join(selected, folder), "file")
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
	selected := profileFolder(t)
	versions := filepath.Join(selected, folder, "installed-execution")
	for _, version := range []string{"a", "b", "c"} {
		write(t, filepath.Join(versions, version, "file"), version)
	}
	// One ask each before the folder of the versions, the first of them and its
	// file.
	err := over(selected).RemoveOld(&ending{
		Context: context.Background(),
		left:    3,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	left, err := os.ReadDir(versions)
	if err != nil || len(left) != 2 {
		t.Fatal(len(left), err)
	}
	if err := over(selected).RemoveOld(context.Background()); err != nil {
		t.Fatal(err)
	}
	absent(t, filepath.Join(selected, folder))
}

func TestRemoveOldStopsInsideAVersionAndTheNextCallFinishes(t *testing.T) {
	selected := profileFolder(t)
	version := filepath.Join(selected, folder, "installed-execution", "a")
	for _, name := range []string{"x", "y", "z"} {
		write(t, filepath.Join(version, name), name)
	}
	// The folder of the versions, the version and one file of it.
	err := over(selected).RemoveOld(&ending{
		Context: context.Background(),
		left:    3,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	left, err := os.ReadDir(version)
	if err != nil || len(left) != 2 {
		t.Fatal(len(left), err)
	}
	if err := over(selected).RemoveOld(context.Background()); err != nil {
		t.Fatal(err)
	}
	absent(t, filepath.Join(selected, folder))
}

func TestRemoveOldRemovesALinkToASealedFolderAndNotWhatItHolds(t *testing.T) {
	selected, outside := profileFolder(t), profileFolder(t)
	old := filepath.Join(selected, folder)
	write(t, filepath.Join(outside, "deep", "file"), "outside")
	write(t, filepath.Join(old, "version", "file"), "old")
	for _, link := range []string{filepath.Join(old, "link"), filepath.Join(old, "version", "link")} {
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
	}
	sealed(t, 0o400, filepath.Join(outside, "deep", "file"))
	sealed(t, 0o500, filepath.Join(outside, "deep"), outside)
	before := snapshot(t, outside)
	if err := over(selected).RemoveOld(context.Background()); err != nil {
		t.Fatal(err)
	}
	absent(t, old)
	unchanged(t, outside, before)
}

func TestRemoveOldRemovesSealedTrees(t *testing.T) {
	selected := profileFolder(t)
	first := filepath.Join(selected, folder, "version")
	second := filepath.Join(first, "second")
	third := filepath.Join(second, "third")
	for _, directory := range []string{first, second, third} {
		write(t, filepath.Join(directory, "file"), "sealed")
		sealed(t, 0o400, filepath.Join(directory, "file"))
	}
	sealed(t, 0o500, third, second, first, filepath.Join(selected, folder))
	if err := over(selected).RemoveOld(context.Background()); err != nil {
		t.Fatal(err)
	}
	absent(t, filepath.Join(selected, folder))
}

func TestRemoveOldLeavesAnUnreadableFolderAndRemovesItsSiblings(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind the superuser")
	}
	selected := profileFolder(t)
	old := filepath.Join(selected, folder)
	unreadable := filepath.Join(old, "unreadable")
	write(t, filepath.Join(unreadable, "file"), "kept")
	for _, sibling := range []string{"a", "z"} {
		write(t, filepath.Join(old, sibling, "file"), sibling)
	}
	sealed(t, 0o000, unreadable)
	if err := over(selected).RemoveOld(context.Background()); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	left, err := os.ReadDir(old)
	if err != nil || len(left) != 1 || left[0].Name() != "unreadable" {
		t.Fatal(left, err)
	}
	info, err := os.Lstat(unreadable)
	if err != nil || info.Mode().Perm() != 0 {
		t.Fatal("the permission was changed", info.Mode(), err)
	}
	sealed(t, 0o700, unreadable)
	holds(t, filepath.Join(unreadable, "file"), "kept")
}

func TestRemoveFolderRefusesAFolderReplacedSinceItsLook(t *testing.T) {
	for _, replacement := range []string{"folder", "link", "file"} {
		selected, outside := profileFolder(t), profileFolder(t)
		old := filepath.Join(selected, folder)
		version := filepath.Join(old, "version")
		write(t, filepath.Join(version, "file"), "first")
		write(t, filepath.Join(outside, "file"), "outside")
		fd, device := opened(t, old)
		found := looked(t, fd, "version")
		if err := os.Rename(version, filepath.Join(old, "moved")); err != nil {
			t.Fatal(err)
		}
		var err error
		switch replacement {
		case "folder":
			write(t, filepath.Join(version, "file"), "second")
			sealed(t, 0o500, version)
		case "link":
			err = os.Symlink(outside, version)
		case "file":
			write(t, version, "second")
		}
		if err != nil {
			t.Fatal(err)
		}
		sealed(t, 0o500, outside)
		before, beyond := snapshot(t, old), snapshot(t, outside)
		if err := removeFolder(context.Background(), nil, fd, "version", found, device); !errors.Is(err, domain.ErrMoved) || errors.Is(err, errBroken) {
			t.Fatal(replacement, err)
		}
		unchanged(t, old, before)
		unchanged(t, outside, beyond)
	}
}

func TestRemoveFolderRefusesAnotherVolumeAndAnotherAccount(t *testing.T) {
	selected := profileFolder(t)
	old := filepath.Join(selected, folder)
	write(t, filepath.Join(old, "version", "file"), "kept")
	sealed(t, 0o500, filepath.Join(old, "version"))
	fd, device := opened(t, old)
	found := looked(t, fd, "version")
	before := snapshot(t, old)
	if err := removeFolder(context.Background(), nil, fd, "version", found, device+1); !errors.Is(err, domain.ErrOtherVolume) {
		t.Fatal(err)
	}
	found.Uid++
	if err := removeFolder(context.Background(), nil, fd, "version", found, device); !errors.Is(err, domain.ErrNotOwned) {
		t.Fatal(err)
	}
	unchanged(t, old, before)
}

// home is a new temporary home below ancestors that qualification accepts. On
// Linux the shared temporary directory is none, so it is below the checkout.
func home(t *testing.T) string {
	t.Helper()
	base := profileFolder(t)
	if runtime.GOOS == "linux" {
		parent := filepath.Join("..", "..", "..", "..", "..", "..", "..", "_output", "tmp")
		err := os.MkdirAll(parent, 0o700)
		if err == nil {
			base, err = os.MkdirTemp(parent, "versions-")
		}
		if err == nil {
			base, err = filepath.Abs(base)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(base); err != nil {
				t.Error(err)
			}
		})
	}
	base, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	return base
}

// launched is the production layout in a temporary home, qualified as a launch
// does it.
func launched(t *testing.T) (folderOfProfile string, qualified *profile.Qualified) {
	t.Helper()
	folderOfProfile = filepath.Join(home(t), "Library", "Application Support", "io.github.legrch.farol")
	root := filepath.Join(folderOfProfile, "farol-state", "go-core")
	for _, child := range []string{"computer", "chat", "task"} {
		if err := os.MkdirAll(filepath.Join(root, child), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var stat unix.Stat_t
	if err := unix.Stat(root, &stat); err != nil {
		t.Fatal(err)
	}
	qualified, err := profile.Qualify(profile.Binding{
		ProfileID: "selected",
		Root:      root,
		Device:    uint64(stat.Dev),
		Inode:     stat.Ino,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = qualified.Close() })
	return folderOfProfile, qualified
}

func TestRemoveOldRemovesThroughTheQualifiedProfile(t *testing.T) {
	directory, qualified := launched(t)
	write(t, filepath.Join(directory, folder, "version", "file"), "old")
	if err := New(qualified, directory).RemoveOld(context.Background()); err != nil {
		t.Fatal(err)
	}
	absent(t, filepath.Join(directory, folder))
}

func TestRemoveOldRefusesAProfileOrAnAncestorReplacedByALink(t *testing.T) {
	for _, replaced := range []string{"profile", "ancestor"} {
		directory, qualified := launched(t)
		write(t, filepath.Join(directory, folder, "version", "file"), "old")
		repo := New(qualified, directory)
		name, below := directory, ""
		if replaced == "ancestor" {
			name, below = filepath.Dir(directory), filepath.Base(directory)
		}
		other := profileFolder(t)
		version := filepath.Join(other, below, folder, "version")
		write(t, filepath.Join(version, "file"), "other")
		sealed(t, 0o500, version)
		before := snapshot(t, other)
		if err := os.Rename(name, name+"-real"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, name); err != nil {
			t.Fatal(err)
		}
		if err := repo.RemoveOld(context.Background()); !errors.Is(err, profile.Refused) {
			t.Fatal(replaced, err)
		}
		unchanged(t, other, before)
		holds(t, filepath.Join(name+"-real", below, folder, "version", "file"), "old")
	}
}

// meddling is a context that changes the tree when it is asked for the time at,
// which is before an entry. It never ends.
type meddling struct {
	context.Context
	asked  int
	at     int
	meddle func()
}

func (m *meddling) Err() error {
	m.asked++
	if m.asked == m.at {
		m.meddle()
	}
	return nil
}

func TestRemoveOldStopsWhenAFolderItEmptiesIsMovedOut(t *testing.T) {
	// The asks go before the folder of the versions, the version, then what the
	// version holds and what that folder holds.
	for _, tc := range []struct {
		name  string
		at    int
		moved []string
	}{
		{"emptying the version", 3, []string{"a"}},
		{"emptying a folder of the version", 4, []string{"a"}},
		{"the folder of the versions", 4, nil},
	} {
		selected := profileFolder(t)
		versions := filepath.Join(selected, folder, "installed-execution")
		inside := filepath.Join(versions, "a", "inside")
		for _, name := range []string{"x", "y", "z"} {
			write(t, filepath.Join(inside, name), name)
		}
		if tc.at == 3 {
			// Whichever entry comes first, its folder would need a new mode.
			sealed(t, 0o500, inside)
		}
		from := filepath.Join(append([]string{versions}, tc.moved...)...)
		to := filepath.Join(selected, "moved")
		var before map[string]string
		ctx := &meddling{
			Context: context.Background(),
			at:      tc.at,
			meddle: func() {
				if err := os.Rename(from, to); err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(to, "new"), "new")
				before = snapshot(t, to)
			},
		}
		if err := over(selected).RemoveOld(ctx); !errors.Is(err, domain.ErrMoved) {
			t.Fatal(tc.name, err)
		}
		if ctx.asked != tc.at {
			t.Fatal(tc.name, "went on after the move", ctx.asked)
		}
		unchanged(t, to, before)
	}
}

func TestRemoveOldKeepsAnEmptyFolderThatTookThePlaceOfTheEmptiedOne(t *testing.T) {
	selected := profileFolder(t)
	version := filepath.Join(selected, folder, "version")
	write(t, filepath.Join(version, "file"), "old")
	// Before the only file: it goes by another hand, so nothing but the removal
	// of the folder itself is left to do.
	ctx := &meddling{
		Context: context.Background(),
		at:      2,
		meddle: func() {
			err := os.Remove(filepath.Join(version, "file"))
			if err == nil {
				err = os.Rename(version, filepath.Join(selected, "moved"))
			}
			if err == nil {
				err = os.Mkdir(version, 0o700)
			}
			if err != nil {
				t.Fatal(err)
			}
		},
	}
	if err := over(selected).RemoveOld(ctx); !errors.Is(err, domain.ErrMoved) {
		t.Fatal(err)
	}
	for _, kept := range []string{version, filepath.Join(selected, "moved")} {
		if info, err := os.Lstat(kept); err != nil || !info.IsDir() {
			t.Fatal(kept, err)
		}
	}
}
