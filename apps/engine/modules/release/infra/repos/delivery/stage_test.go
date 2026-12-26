//go:build darwin || linux

package delivery

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

const folder = "download-" + id

func makeFolder(t *testing.T, r *Repo, root string) delivery.Identity {
	t.Helper()
	is, err := r.Make(root, folder)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Mkdir(filepath.Join(root, folder, "archives"), 0o700),
		os.WriteFile(filepath.Join(root, folder, "archives", "part"), []byte("part"), 0o600)); err != nil {
		t.Fatal(err)
	}
	return is
}

func TestMakeSaysWhichFolderItMade(t *testing.T) {
	root, r := updateRoot(t), New()
	is, err := r.Make(root, folder)
	if err != nil || is.Birth == "" || is.Birth == "0" {
		t.Fatal(is, err)
	}
	found, err := r.Look(root, folder)
	if err != nil || found == nil || found.Identity != is || !found.Private {
		t.Fatal(found, err)
	}
	if _, err := r.Make(root, folder); err == nil {
		t.Error("a folder was made twice")
	}
	if err := errors.Join(r.Drop(root, folder), r.Drop(root, folder)); err != nil || names(t, root) != "" {
		t.Error(names(t, root), err)
	}
	if found, err := r.Look(root, folder); found != nil || err != nil {
		t.Error(found, err)
	}
}

func TestDropKeepsAFolderThatHoldsSomething(t *testing.T) {
	root, r := updateRoot(t), New()
	makeFolder(t, r, root)
	if r.Drop(root, folder) == nil || names(t, root) != folder {
		t.Error(names(t, root))
	}
}

func TestLookSeesALinkAsOne(t *testing.T) {
	root, r := updateRoot(t), New()
	if err := os.Symlink(root, filepath.Join(root, folder)); err != nil {
		t.Fatal(err)
	}
	if found, err := r.Look(root, folder); err != nil || found == nil || found.Private {
		t.Error(found, err)
	}
}

func TestRetireRemovesTheFolderThatWasMade(t *testing.T) {
	root, r := updateRoot(t), New()
	is := makeFolder(t, r, root)
	if err := r.Retire(root, folder, is); err != nil || names(t, root) != "" {
		t.Error(names(t, root), err)
	}
	if err := r.Retire(root, folder, is); err != nil {
		t.Error("a folder that is gone:", err)
	}
}

func TestRetirePutsAnotherFolderBack(t *testing.T) {
	root, r := updateRoot(t), New()
	is := makeFolder(t, r, root)
	is.Inode += "1"
	var failure *delivery.Failure
	if err := r.Retire(root, folder, is); !errors.As(err, &failure) || failure.Code != delivery.FolderChanged {
		t.Error(err)
	}
	if names(t, root) != folder || content(t, root, folder+"/archives/part") != "part" {
		t.Error(names(t, root))
	}
	// One that cannot go back stays whole under the other name.
	rename := r.system.rename
	calls := 0
	r.system.rename = func(from int, name string, to int, other string) error {
		if calls++; calls > 1 {
			return unix.EIO
		}
		return rename(from, name, to, other)
	}
	if err := r.Retire(root, folder, is); !errors.As(err, &failure) || failure.Code != delivery.FolderDisplaced {
		t.Error(err)
	}
	if content(t, root, folder+".removing/archives/part") != "part" {
		t.Error(names(t, root))
	}
}

func TestRemoveEmptiesOnlyTheFolderItWasGiven(t *testing.T) {
	root, r := updateRoot(t), New()
	is := makeFolder(t, r, root)
	other := is
	other.Birth += "1"
	if r.Remove(root, folder, other) == nil || content(t, root, folder+"/archives/part") != "part" {
		t.Error("another folder was emptied")
	}
	if err := r.Remove(root, folder, is); err != nil || names(t, root) != "" {
		t.Error(names(t, root), err)
	}
}

func TestAReplacementRootCannotBypassAnActiveClaim(t *testing.T) {
	root := updateRoot(t)
	disk := New()
	owner, err := disk.Claim(root)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Release()
	if err := os.Rename(root, root+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if owner.Current(nil) {
		t.Fatal("followed the new root")
	}
	if another, err := New().Claim(root); err == nil {
		another.Release()
		t.Fatal("two owners of the same profile")
	}
}
