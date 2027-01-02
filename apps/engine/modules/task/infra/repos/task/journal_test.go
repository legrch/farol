//go:build darwin || linux

package task

// The native tests exercise disposable local files only; even a PASS is not power-loss, provider/process,
// installed backend or live-task acceptance.
import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/pkg/profile"
)

func filesystemNativeRoot(t *testing.T) FilesystemRoot {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// testing.TempDir creates its per-test child with 0777 (subject to umask).
	// Boot supplies a private root; model that prerequisite explicitly instead
	// of weakening the production adapter's exact 0700 qualification.
	path = filepath.Join(path, "private-journal")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		t.Fatal(err)
	}
	return FilesystemRoot{
		ProfileID: "dev",
		Path:      path,
		Device:    uint64(stat.Dev),
		Inode:     uint64(stat.Ino),
	}
}
func filesystemNativeOpen(t *testing.T, root FilesystemRoot) *Filesystem {
	t.Helper()
	j, err := OpenFilesystem(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !j.closed {
			if err := j.Close(); err != nil {
				t.Error(err)
			}
		}
	})
	return j
}
func TestFilesystemNativeRetainedRoundtripAndExclusiveLease(t *testing.T) {
	root := filesystemNativeRoot(t)
	j := filesystemNativeOpen(t, root)
	filesystemLaunch(t, j, task.Codex)
	final := filesystemComplete(t, j)
	if other, err := OpenFilesystem(root); other != nil || !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("second lease: %+v %v", other, err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := filesystemNativeOpen(t, root)
	snap, err := reopened.FindTask(filesystemCtx, "task")
	if err != nil || snap.Task != final {
		t.Fatalf("snapshot: %+v %v", snap, err)
	}
	op, err := reopened.FindOperation(filesystemCtx, "create")
	if err != nil || op.Receipt.Result != final.Result() {
		t.Fatalf("receipt: %+v %v", op, err)
	}
	wrong := root
	wrong.ProfileID = "other-profile"
	// This owner remains leased. Independent wrong-profile proof follows close.
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	if other, err := OpenFilesystem(wrong); other != nil || err == nil {
		t.Fatalf("foreign profile adopted journal: %+v %v", other, err)
	}
}
func TestFilesystemNativePartialArtifactsFenceWritesKeepCanonicalResult(t *testing.T) {
	for _, entry := range []string{filesystemPendingName, filesystemNextName} {
		t.Run(entry, func(t *testing.T) {
			root := filesystemNativeRoot(t)
			j := filesystemNativeOpen(t, root)
			filesystemLaunch(t, j, task.Codex)
			filesystemComplete(t, j)
			if err := j.Close(); err != nil {
				t.Fatal(err)
			}
			// A fixture-created partial artifact tests inspection, not a real crash or
			// unknown-operation retry. No promotion/removal of that artifact is allowed.
			path := filepath.Join(root.Path, entry)
			if err := os.WriteFile(path, []byte("partial fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			readonly := filesystemNativeOpen(t, root)
			op, err := readonly.FindOperation(filesystemCtx, "create")
			if err != nil || op.Receipt.Result != "retained first result" {
				t.Fatalf("retained result: %+v %v", op, err)
			}
			if _, err := readonly.FindOperation(filesystemCtx, "missing"); !errors.Is(err, domain.ErrUnknown) {
				t.Fatal(err)
			}
			before, _ := readonly.FindTask(filesystemCtx, "task")
			if err := readonly.RecordObservation(filesystemCtx, repoport.RecordObservationParams{
				Snapshot: *before,
				Task:     before.Task,
			}); !errors.Is(err, domain.ErrUnknown) {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "partial fixture" {
				t.Fatal("partial publication recovered or deleted")
			}
		})
	}
}
func TestFilesystemNativeMissingCanonicalCannotReset(t *testing.T) {
	root := filesystemNativeRoot(t)
	j := filesystemNativeOpen(t, root)
	filesystemLaunch(t, j, task.Codex)
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(root.Path, filesystemImageName)
	if err := os.Remove(image); err != nil {
		t.Fatal(err)
	}
	if other, err := OpenFilesystem(root); other != nil || !errors.Is(err, domain.ErrUnknown) {
		t.Fatalf("missing canonical reset: %+v %v", other, err)
	}
	if _, err := os.Lstat(image); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing image recreated")
	}
}
func TestFilesystemNativeUnsafeEntriesAreNonblockingAndUnmodified(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "fifo", "mode", "partial-json"} {
		t.Run(kind, func(t *testing.T) {
			root := filesystemNativeRoot(t)
			j := filesystemNativeOpen(t, root)
			if err := j.Close(); err != nil {
				t.Fatal(err)
			}
			image := filepath.Join(root.Path, filesystemImageName)
			switch kind {
			case "symlink":
				target := filepath.Join(t.TempDir(), "owned-target")
				if err := os.Rename(image, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, image); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(image, filepath.Join(t.TempDir(), "owned-alias")); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := os.Remove(image); err != nil {
					t.Fatal(err)
				}
				if err := unix.Mkfifo(image, 0600); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err := os.Chmod(image, 0644); err != nil {
					t.Fatal(err)
				}
			case "partial-json":
				if err := os.WriteFile(image, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if other, err := OpenFilesystem(root); other != nil || err == nil {
				t.Fatalf("unsafe entry adopted: %+v %v", other, err)
			}
			info, err := os.Lstat(image)
			if err != nil {
				t.Fatal("unsafe evidence deleted")
			}
			if kind == "symlink" && info.Mode()&os.ModeSymlink == 0 || kind == "fifo" && info.Mode()&os.ModeNamedPipe == 0 || kind == "mode" && info.Mode().Perm() != 0644 {
				t.Fatal("unsafe entry repaired")
			}
		})
	}
}
func TestFilesystemNativeApprovedIdentityAndPrivateDirectory(t *testing.T) {
	for _, kind := range []string{"identity", "mode", "unexpected-entry"} {
		t.Run(kind, func(t *testing.T) {
			root := filesystemNativeRoot(t)
			switch kind {
			case "identity":
				root.Inode++
			case "mode":
				if err := os.Chmod(root.Path, 0755); err != nil {
					t.Fatal(err)
				}
			case "unexpected-entry":
				if err := os.WriteFile(filepath.Join(root.Path, "unowned"), []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if j, err := OpenFilesystem(root); j != nil || err == nil {
				t.Fatalf("unapproved root opened: %+v %v", j, err)
			}
			if _, err := os.Lstat(filepath.Join(root.Path, filesystemImageName)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unapproved root mutated")
			}
		})
	}
}

// Only a task no Chat turn started, and not seen at its end, asks for anything.
// The read takes no lease, so it needs no open journal.
func TestUnfinishedTellsOfAHandedOffTaskNotSeenAtItsEnd(t *testing.T) {
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	if err := unix.Lstat(directory, &stat); err != nil {
		t.Fatal(err)
	}
	root := profile.Root{
		ProfileID: "dev",
		Path:      directory,
		Device:    uint64(stat.Dev),
		Inode:     uint64(stat.Ino),
	}
	image := filepath.Join(directory, filesystemImageName)
	if got := Unfinished(root); got {
		t.Fatal("a journal that is not there holds a task", got)
	}
	publish := func(change func(*task.Stored), parent task.Parent) {
		t.Helper()
		j, m := filesystemFixture(t)
		i, prepared := filesystemCreate(t, task.Codex)
		i.Parent = parent
		prepared = revised(t, prepared, func(v *task.Stored) { v.Parent = parent })
		if _, err := j.AdmitTask(filesystemCtx, repoport.AdmitTaskParams{
			Intent:   i,
			Revision: 0,
			Prepared: prepared,
		}); err != nil {
			t.Fatal(err)
		}
		if change != nil {
			ref := filesystemReference(task.Codex, i.OperationID)
			if err := j.RecordProgress(filesystemCtx, repoport.RecordProgressParams{
				OperationID: i.OperationID,
				Lineage:     ref,
			}); err != nil {
				t.Fatal(err)
			}
			prepared = revised(t, prepared, func(v *task.Stored) {
				v.Run.Reference, v.Run.Lifecycle, v.Run.DispatchID = ref, task.Running, i.OperationID
			})
			prepared = revised(t, prepared, change)
			if err := j.FinishTask(filesystemCtx, repoport.FinishTaskParams{
				OperationID: i.OperationID,
				Receipt: task.Receipt{
					State:     task.Known,
					Reference: ref,
					Lifecycle: prepared.Lifecycle(),
				},
				Task: prepared,
			}); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(image, m.data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ended := func(as task.Lifecycle) func(*task.Stored) {
		return func(v *task.Stored) { v.Run.Lifecycle, v.Admission.State = as, task.AdmissionClosed }
	}
	for name, tc := range map[string]struct {
		change     func(*task.Stored)
		parent     task.Parent
		unfinished bool
	}{
		"its start pending": {unfinished: true},
		"running":           {change: func(*task.Stored) {}, unfinished: true},
		"completed":         {change: ended(task.Completed)},
		"a Chat's start pending": {parent: task.Parent{
			ThreadID: "parent",
			TurnID:   "parent-turn",
		}},
		"a Chat's, running": {
			change: func(*task.Stored) {},
			parent: task.Parent{
				ThreadID: "parent",
				TurnID:   "parent-turn",
			},
		},
	} {
		publish(tc.change, tc.parent)
		if got := Unfinished(root); got != tc.unfinished {
			t.Fatal(name, got)
		}
	}
	publish(nil, task.Parent{})
	for name, other := range map[string]profile.Root{
		"another profile":   {ProfileID: "other", Path: root.Path, Device: root.Device, Inode: root.Inode},
		"another directory": {ProfileID: root.ProfileID, Path: root.Path, Device: root.Device, Inode: root.Inode + 1},
	} {
		if got := Unfinished(other); got {
			t.Fatal(name, got)
		}
	}
	if err := os.Chmod(image, 0644); err != nil {
		t.Fatal(err)
	}
	if got := Unfinished(root); got {
		t.Fatal("an image others could write was read", got)
	}
	if err := os.Remove(image); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(image, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := Unfinished(root); got {
		t.Fatal("a damaged image", got)
	}
}
