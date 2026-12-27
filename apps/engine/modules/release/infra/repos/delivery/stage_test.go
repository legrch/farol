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

// These tests use disposable update roots and simulate changes at repository boundaries.
func TestGuardedRetireKeepsArchiveWhenRecordsChange(t *testing.T) {
	for _, scenario := range []string{"ready before rename", "ready after rename", "pending replaced"} {
		t.Run(scenario, func(t *testing.T) {
			root, r := updateRoot(t), New()
			is := makeFolder(t, r, root)
			if err := r.Begin(root, began); err != nil {
				t.Fatal(err)
			}
			owner, err := r.Claim(root)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Release()
			_, pendingDigest, err := r.PendingRecord(root)
			if err != nil || pendingDigest == "" {
				t.Fatal(pendingDigest, err)
			}
			const foreign = "foreign record"
			if scenario == "ready before rename" {
				if err := os.WriteFile(filepath.Join(root, readyFile), []byte(foreign), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "pending replaced" {
				if err := os.WriteFile(filepath.Join(root, intentFile), []byte(foreign), 0600); err != nil {
					t.Fatal(err)
				}
			}
			renamed := false
			if scenario == "ready after rename" {
				rename := r.system.exclusive
				r.system.exclusive = func(fd int, name, other string) error {
					err := rename(fd, name, other)
					if err == nil && name == folder && other == folder+delivery.RemovingSuffix {
						renamed = true
						if writeErr := os.WriteFile(filepath.Join(root, readyFile), []byte(foreign), 0600); writeErr != nil {
							t.Fatal(writeErr)
						}
					}
					return err
				}
			}
			if err := r.GuardFolders(owner, pendingDigest, "").Retire(root, folder, is); err == nil {
				t.Fatal("retired a folder after a record changed")
			}
			if scenario == "ready after rename" && !renamed {
				t.Fatal("did not reach the post-rename boundary")
			}
			archive := filepath.Join(root, folder, "archives", "part")
			if _, err := os.Stat(archive); os.IsNotExist(err) {
				archive = filepath.Join(root, folder+delivery.RemovingSuffix, "archives", "part")
			}
			data, err := os.ReadFile(archive)
			if err != nil || string(data) != "part" {
				t.Fatalf("archive changed or disappeared: %q, %v", data, err)
			}
			record := readyFile
			if scenario == "pending replaced" {
				record = intentFile
			}
			if got := content(t, root, record); got != foreign {
				t.Fatalf("foreign record changed: %q", got)
			}
		})
	}
}

func TestInterruptPendingDoesNotWriteIntoReplacementRoot(t *testing.T) {
	root, r := updateRoot(t), New()
	if err := r.Begin(root, began); err != nil {
		t.Fatal(err)
	}
	owner, err := r.Claim(root)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Release()
	intent, pendingDigest, err := r.PendingRecord(root)
	if err != nil || intent == nil || pendingDigest == "" {
		t.Fatal(intent, pendingDigest, err)
	}
	pending := content(t, root, intentFile)
	if err := os.Rename(root, root+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, intentFile), []byte(pending), 0600); err != nil {
		t.Fatal(err)
	}
	const sentinel = "foreign interrupted receipt"
	if err := os.WriteFile(filepath.Join(root, interruptedFile), []byte(sentinel), 0600); err != nil {
		t.Fatal(err)
	}
	if err := r.InterruptPending(root, *intent, 1_796_000_000_123, owner, pendingDigest, ""); err == nil {
		t.Fatal("interrupted a replaced root")
	}
	if got := content(t, root, interruptedFile); got != sentinel {
		t.Fatalf("foreign receipt overwritten: %q", got)
	}
	if got := content(t, root, intentFile); got != pending {
		t.Fatalf("foreign pending changed: %q", got)
	}
}
