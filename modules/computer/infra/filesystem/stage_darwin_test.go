//go:build darwin

package filesystem

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/ports/store"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
)

type scratchSyncMutation struct {
	mutationFS
	destination fileVersion
	afterSync   func() error
}

func (m scratchSyncMutation) sync(fd int) error {
	if err := m.mutationFS.sync(fd); err != nil {
		return err
	}
	v, err := m.mutationFS.stat(fd)
	if err != nil {
		return err
	}
	if v.inode(m.destination) {
		return m.afterSync()
	}
	return nil
}

// Disposable native filesystem only. Same-account adversarial processes and
// the full owner, journal, shell and desktop lifecycle are outside this test.
func TestNativeStagedScratchPublicationAndRefusal(t *testing.T) {
	for _, name := range []string{"publish", "publish_held", "collision", "guard_refused", "wrong_stage", "wrong_root", "source_replaced", "published_replaced", "cancel_after_publish", "replaced_after_sync", "cancel_after_sync", "cancel_before_mkdir", "cancel_after_mkdir", "destination_appeared", "destination_sync_failed"} {
		t.Run(name, func(t *testing.T) {
			base, err := os.MkdirTemp("/private/tmp", "farol-scratch-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(base); err != nil {
					t.Error(err)
				}
			})
			stagePath, workspace := filepath.Join(base, "stage"), filepath.Join(base, "workspace")
			for _, path := range []string{stagePath, workspace} {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			var stageStat, wsStat unix.Stat_t
			if err := unix.Lstat(stagePath, &stageStat); err != nil {
				t.Fatal(err)
			}
			if err := unix.Lstat(workspace, &wsStat); err != nil {
				t.Fatal(err)
			}
			stageFD, err := unix.Open(stagePath, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(stageFD)
			root := port.Root{Path: workspace, Device: strconv.FormatUint(uint64(wsStat.Dev), 10), Inode: strconv.FormatUint(wsStat.Ino, 10)}
			stage := port.Root{Path: stagePath, Device: strconv.FormatUint(uint64(stageStat.Dev), 10), Inode: strconv.FormatUint(stageStat.Ino, 10)}
			id := "00000000-0000-4000-8000-000000000001"
			op := mutation.Scratch{Binding: mutation.ScratchBinding{RunID: id, Root: workspace, Leaf: mutation.ScratchPath(id), RootIdentity: mutation.DirectoryIdentity{Device: root.Device, Inode: root.Inode}, ExpectedInventory: mutation.EmptyScratchInventory}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			guards, checks := 0, 0
			r := store.MutationRequest{Workspace: store.MutationDescriptor{WorkspaceID: "work", Root: workspace, ApprovedRoot: root}, Operation: op, BeforePublish: func(context.Context) error {
				checks++
				if (name == "cancel_before_mkdir" && checks == 1) || (name == "cancel_after_mkdir" && checks == 2) {
					cancel()
				}
				if name == "source_replaced" && checks == 2 {
					entries, err := os.ReadDir(stagePath)
					if err != nil || len(entries) != 1 {
						return errors.New("candidate unavailable")
					}
					path := filepath.Join(stagePath, entries[0].Name())
					if err := os.Rename(path, path+"-held"); err != nil {
						return err
					}
					if err := os.Mkdir(path, 0700); err != nil {
						return err
					}
				}
				return nil
			}, WithPublication: func(_ context.Context, f func() error) error {
				guards++
				if name == "guard_refused" {
					return errors.New("guard refused")
				}
				// An empty directory is what a plain rename would silently replace.
				if name == "destination_appeared" {
					if err := os.Mkdir(filepath.Join(workspace, op.Path()), 0700); err != nil {
						return err
					}
				}
				err := f()
				if err != nil {
					return err
				}
				if name == "cancel_after_publish" {
					cancel()
				}
				if name == "published_replaced" {
					path := filepath.Join(workspace, op.Path())
					if err := os.Rename(path, path+"-held"); err != nil {
						return err
					}
					if err := os.Mkdir(path, 0700); err != nil {
						return err
					}
				}
				return nil
			}}
			r.HoldScratchDirectory = name == "publish_held"
			if name == "collision" {
				if err := os.Mkdir(filepath.Join(workspace, op.Path()), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if name == "wrong_stage" {
				stage.Inode = "999999"
			}
			if name == "wrong_root" {
				r.Workspace.ApprovedRoot.Inode = "999999"
			}
			native := NewMutable(base)
			if name == "replaced_after_sync" || name == "cancel_after_sync" {
				native.fs = scratchSyncMutation{mutationFS: native.fs, destination: fileVersion{dev: uint64(wsStat.Dev), ino: wsStat.Ino}, afterSync: func() error {
					if name == "cancel_after_sync" {
						cancel()
						return nil
					}
					path := filepath.Join(workspace, op.Path())
					if err := os.Rename(path, path+"-held"); err != nil {
						return err
					}
					return os.Mkdir(path, 0700)
				}}
			}
			if name == "destination_sync_failed" {
				native.fs = cleanupSyncFailure{native.fs}
			}
			result, err := native.CreateStagedScratch(ctx, r, stageFD, stage)
			entries, listErr := os.ReadDir(stagePath)
			if listErr != nil {
				t.Fatal(listErr)
			}
			switch name {
			case "publish", "publish_held":
				if err != nil || result == nil || !result.Directory.Valid() || guards != 1 || len(entries) != 0 {
					t.Fatalf("publication: %#v %v guards=%d stage=%d", result, err, guards, len(entries))
				}
				var got unix.Stat_t
				if err := unix.Lstat(filepath.Join(workspace, op.Path()), &got); err != nil || result.Directory.Device != strconv.FormatUint(uint64(got.Dev), 10) || result.Directory.Inode != strconv.FormatUint(got.Ino, 10) {
					t.Fatalf("identity: %#v %v", got, err)
				}
				if name == "publish_held" {
					if result.ScratchDirectory == nil || result.ScratchDirectory.Check(result.Directory) != nil {
						t.Fatal("missing original descriptor")
					}
					path := filepath.Join(workspace, op.Path())
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
					var replacement unix.Stat_t
					if err := unix.Lstat(path, &replacement); err != nil || replacement.Ino == got.Ino {
						t.Fatal("held inode reused", err)
					}
					if err := result.ScratchDirectory.Close(); err != nil {
						t.Fatal(err)
					}
					if err := result.ScratchDirectory.Close(); err != nil {
						t.Fatal(err)
					}
					if err := result.ScratchDirectory.Check(result.Directory); err == nil {
						t.Fatal("closed descriptor accepted")
					}
				} else if result.ScratchDirectory != nil {
					t.Fatal("unrequested custody")
				}
			case "wrong_stage", "wrong_root":
				if err == nil || result != nil || guards != 0 || len(entries) != 0 {
					t.Fatalf("invalid identity admitted: %#v %v", result, err)
				}
			case "collision":
				if err == nil || result != nil || guards != 0 || len(entries) != 0 {
					t.Fatalf("collision: %#v %v guards=%d stage=%d", result, err, guards, len(entries))
				}
			case "published_replaced", "cancel_after_publish", "replaced_after_sync", "cancel_after_sync", "destination_sync_failed":
				var failure *authority.Failure
				if !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || result == nil || !result.Directory.Valid() || guards != 1 {
					t.Fatalf("post-publication outcome: %#v %v guards=%d", result, err, guards)
				}
			case "cancel_before_mkdir":
				if err == nil || result != nil || guards != 0 || len(entries) != 0 {
					t.Fatalf("cancel created candidate: %#v %v", result, err)
				}
			case "cancel_after_mkdir":
				var failure *authority.Failure
				if !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || result == nil || len(entries) != 1 {
					t.Fatalf("cancel lost candidate: %#v %v", result, err)
				}
			case "source_replaced":
				var failure *authority.Failure
				if !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || result == nil || guards != 1 || len(entries) != 2 {
					t.Fatalf("replacement: %#v %v guards=%d stage=%d", result, err, guards, len(entries))
				}
				if _, err := os.Lstat(filepath.Join(workspace, op.Path())); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("replacement published: %v", err)
				}
			case "destination_appeared":
				var failure *authority.Failure
				if !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || result == nil || guards != 1 || len(entries) != 1 {
					t.Fatalf("late destination: %#v %v guards=%d stage=%d", result, err, guards, len(entries))
				}
				var foreign unix.Stat_t
				if err := unix.Lstat(filepath.Join(workspace, op.Path()), &foreign); err != nil || strconv.FormatUint(foreign.Ino, 10) == result.Directory.Inode {
					t.Fatal("late destination was replaced", err)
				}
			case "guard_refused":
				var failure *authority.Failure
				if !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || result == nil || !result.Directory.Valid() || guards != 1 || len(entries) != 1 {
					t.Fatalf("guard: %#v %v guards=%d stage=%d", result, err, guards, len(entries))
				}
				if _, err := os.Lstat(filepath.Join(workspace, op.Path())); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected publication: %v", err)
				}
			}
		})
	}
}

// Qualifies only the native primitive in this disposable local filesystem.
// It does not establish ownership against another process with the same UID.
func TestScratchExclusivePublicationNative(t *testing.T) {
	base := t.TempDir()
	stage, destination := filepath.Join(base, "stage"), filepath.Join(base, "destination")
	for _, p := range []string{stage, destination} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	stageFD, err := unix.Open(stage, flags, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(stageFD)
	destFD, err := unix.Open(destination, flags, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(destFD)
	if err := unix.Mkdirat(stageFD, "candidate", 0700); err != nil {
		t.Fatal(err)
	}
	candidateFD, err := unix.Openat(stageFD, "candidate", flags, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(candidateFD)
	var candidate, published unix.Stat_t
	if err := unix.Fstat(candidateFD, &candidate); err != nil {
		t.Fatal(err)
	}
	if err := unix.RenameatxNp(stageFD, "candidate", destFD, "leaf", unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY); err != nil {
		t.Fatal(err)
	}
	if err := unix.Fstatat(destFD, "leaf", &published, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		t.Fatal(err)
	}
	if candidate.Dev != published.Dev || candidate.Ino != published.Ino {
		t.Fatal("published directory differs from pinned candidate")
	}
	if err := unix.Mkdirat(stageFD, "second", 0700); err != nil {
		t.Fatal(err)
	}
	if err := unix.RenameatxNp(stageFD, "second", destFD, "leaf", unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY); !errors.Is(err, unix.EEXIST) {
		t.Fatalf("collision did not refuse: %v", err)
	}
	var after unix.Stat_t
	if err := unix.Fstatat(destFD, "leaf", &after, unix.AT_SYMLINK_NOFOLLOW); err != nil || after.Dev != candidate.Dev || after.Ino != candidate.Ino {
		t.Fatal("collision changed original", err)
	}
	if err := unix.Renameat(destFD, "leaf", destFD, "moved"); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkdirat(destFD, "leaf", 0700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Fstatat(destFD, "leaf", &after, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		t.Fatal(err)
	}
	if after.Dev == candidate.Dev && after.Ino == candidate.Ino {
		t.Fatal("replacement not detectable against retained descriptor")
	}
}
