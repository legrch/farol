//go:build darwin || linux

package folder

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// tree is a directory with a file, a link to the directory and a folder inside.
func tree(t *testing.T) (base, folder, file, link string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder, file, link = filepath.Join(base, "folder"), filepath.Join(base, "file"), filepath.Join(base, "link")
	if err := os.MkdirAll(filepath.Join(folder, "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(folder, link); err != nil {
		t.Fatal(err)
	}
	return base, folder, file, link
}

func gone(t *testing.T, label string, err error) {
	t.Helper()
	if !errors.Is(err, repoport.RootGone) {
		t.Error(label, err)
	}
}

func unknown(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil || errors.Is(err, repoport.RootGone) {
		t.Error(label, err)
	}
}

func TestOnlyADirectoryIsMeasured(t *testing.T) {
	base, folder, file, link := tree(t)
	roots := Roots{}
	identity, err := roots.IdentifyRoot(folder)
	if err != nil || identity.Device == "" || identity.Inode == "" || roots.CheckRoot(folder) != nil {
		t.Fatal(identity, err)
	}
	for _, path := range []string{file, link, filepath.Join(base, "absent"), filepath.Join(file, "below")} {
		_, err := roots.IdentifyRoot(path)
		gone(t, path, err)
	}
	// A folder reached through a link is measured and is not its own path.
	through := filepath.Join(link, "inner")
	if _, err := roots.IdentifyRoot(through); err != nil {
		t.Fatal(err)
	}
	gone(t, "through a link", roots.CheckRoot(through))
	gone(t, "absent", roots.CheckRoot(filepath.Join(base, "absent")))
}

// denying makes a mode take part, which it does not for root.
func denying(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory whatever its mode")
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

func TestAFolderThatMayNotBeReadIsStillThere(t *testing.T) {
	_, folder, _, link := tree(t)
	denying(t, folder, 0o000)
	if _, err := (Roots{}).IdentifyRoot(folder); err != nil {
		t.Fatal(err)
	}
	if err := (Roots{}).CheckRoot(folder); err != nil {
		t.Fatal("an unreadable folder was taken as gone", err)
	}
	// The link question is still decided where the open is denied.
	denied := Roots{spelled: func(string) (string, error) { return "", unix.EPERM }}
	if err := denied.CheckRoot(folder); err != nil {
		t.Fatal(err)
	}
	gone(t, "a link", denied.CheckRoot(link))
}

func TestWhatCannotBeAskedIsUnknown(t *testing.T) {
	_, folder, _, _ := tree(t)
	broken := func(string, *unix.Stat_t) error { return unix.EIO }
	_, err := (Roots{lstat: broken}).IdentifyRoot(folder)
	unknown(t, "stat", err)
	for _, failure := range []error{unix.EIO, unix.EMFILE, unix.ENFILE} {
		unknown(t, failure.Error(), Roots{spelled: func(string) (string, error) { return "", failure }}.CheckRoot(folder))
	}
	unknown(t, "walk", Roots{
		lstat:   broken,
		spelled: func(string) (string, error) { return "", unix.EACCES },
	}.CheckRoot(folder))
	// A parent that may not be searched hides what is below it.
	denying(t, folder, 0o000)
	below := filepath.Join(folder, "inner")
	_, err = (Roots{}).IdentifyRoot(below)
	unknown(t, "below", err)
}
