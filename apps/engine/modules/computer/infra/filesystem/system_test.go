//go:build darwin || linux

package filesystem

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
)

// Disposable native filesystem: no live profile, process or journal is used.
func TestNativeScratchMutationRejectsDisplacedParent(t *testing.T) {
	for _, displaced := range []bool{false, true} {
		t.Run(strconv.FormatBool(displaced), func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			workspace := filepath.Join(base, "workspace")
			if err := os.Mkdir(workspace, 0700); err != nil {
				t.Fatal(err)
			}
			const id = "00000000-0000-4000-8000-000000000001"
			leaf := mutation.ScratchPath(id)
			dir := filepath.Join(workspace, leaf)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			var rootStat, dirStat unix.Stat_t
			if unix.Lstat(workspace, &rootStat) != nil || unix.Lstat(dir, &dirStat) != nil {
				t.Fatal("fixture stat")
			}
			root := port.Root{Path: workspace, Device: strconv.FormatUint(uint64(rootStat.Dev), 10), Inode: strconv.FormatUint(rootStat.Ino, 10)}
			binding := mutation.ScratchCleanupBinding{Creation: mutation.Binding{Identity: mutation.Identity{Scope: mutation.ScopeOwnerSettings, OperationID: id, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", RequestDigest: strings.Repeat("a", 64), RelativePath: leaf, Scratch: mutation.ScratchBinding{RunID: id, Root: workspace, Leaf: leaf, RootIdentity: mutation.DirectoryIdentity{Device: root.Device, Inode: root.Inode}, ExpectedInventory: mutation.EmptyScratchInventory}}, Directory: mutation.DirectoryIdentity{Device: strconv.FormatUint(uint64(dirStat.Dev), 10), Inode: strconv.FormatUint(dirStat.Ino, 10)}}
			fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			directoryHold := &scratchDirectoryCustody{fd: fd, identity: binding.Directory, uid: uint32(os.Getuid())}
			t.Cleanup(func() { _ = directoryHold.Close() })
			request := store.MutationRequest{Workspace: store.MutationDescriptor{WorkspaceID: "work", Root: workspace, ApprovedRoot: root}, Operation: mutation.Write{RelativePath: leaf + "/check.txt", Content: "test"}, ScratchParent: &binding, BeforePublish: func(context.Context) error { return nil }, WithPublication: func(_ context.Context, fn func() error) error {
				if displaced {
					if err := os.Rename(dir, dir+"-held"); err != nil {
						return err
					}
					if err := os.Mkdir(dir, 0700); err != nil {
						return err
					}
				}
				return fn()
			}}
			request.HoldScratchFile = true
			request.ScratchDirectoryHold = directoryHold
			out, err := NewMutable(base).Mutate(context.Background(), request)
			if !displaced {
				if err != nil || out == nil || !out.ScratchFile.Valid() || out.ScratchFileHold == nil || out.ScratchFileHold.Check(out.ScratchFile) != nil {
					t.Fatalf("write %#v %v", out, err)
				}
				if b, err := os.ReadFile(filepath.Join(dir, "check.txt")); err != nil || string(b) != "test" {
					t.Fatal("write not visible", err)
				}
				edit := request
				edit.Operation = mutation.Edit{RelativePath: leaf + "/check.txt", ExpectedSHA256: payloadHash([]byte("test")), Edits: []mutation.TextEdit{{OldText: "test", NewText: "updated"}}}
				edit.ScratchExpectedFile = &out.ScratchFile
				edit.ScratchPreviousFile = out.ScratchFileHold
				edited, err := NewMutable(base).Mutate(context.Background(), edit)
				if err != nil || edited == nil || !edited.ScratchFile.Valid() || edited.ScratchFile == out.ScratchFile || edited.ScratchFileHold == nil || edited.ScratchFileHold.Check(edited.ScratchFile) != nil {
					t.Fatalf("edit %#v %v", edited, err)
				}
				if b, err := os.ReadFile(filepath.Join(dir, "check.txt")); err != nil || string(b) != "updated" {
					t.Fatal("edit not visible", err)
				}
				if err := out.ScratchFileHold.Close(); err != nil {
					t.Fatal(err)
				}
				if err := edited.ScratchFileHold.Close(); err != nil {
					t.Fatal(err)
				}
				if edited.ScratchFileHold.Check(edited.ScratchFile) == nil {
					t.Fatal("closed file descriptor accepted")
				}
			} else {
				if err == nil || out != nil {
					t.Fatal("displaced parent admitted")
				}
				for _, path := range []string{dir, dir + "-held"} {
					if _, err := os.Lstat(filepath.Join(path, "check.txt")); !os.IsNotExist(err) {
						t.Fatal("published under displaced parent", err)
					}
				}
			}
		})
	}
}

func TestNativeScratchFileHoldPinsUnlinkedInode(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "check.txt")
	if err := os.WriteFile(path, []byte("same"), 0600); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	fs := nativeMutation{}
	version, err := fs.stat(fd)
	if err != nil {
		_ = unix.Close(fd)
		t.Fatal(err)
	}
	hold, err := fs.holdScratchFile(fd, version)
	if err != nil {
		_ = unix.Close(fd)
		t.Fatal(err)
	}
	if err := unix.Close(fd); err != nil {
		_ = hold.Close()
		t.Fatal(err)
	}
	identity := mutation.DirectoryIdentity{Device: strconv.FormatUint(version.dev, 10), Inode: strconv.FormatUint(version.ino, 10)}
	if err := hold.Check(identity); err != nil {
		_ = hold.Close()
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		_ = hold.Close()
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("same"), 0600); err != nil {
		_ = hold.Close()
		t.Fatal(err)
	}
	var replacement unix.Stat_t
	if err := unix.Lstat(path, &replacement); err != nil || replacement.Ino == version.ino {
		_ = hold.Close()
		t.Fatal("held inode was reused", err)
	}
	if hold.Check(identity) == nil {
		_ = hold.Close()
		t.Fatal("unlinked original accepted as live file")
	}
	if err := hold.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRepositoryConfigNativeOrdinaryReadCreateEdit(t *testing.T) {
	d, home, repo := repositoryConfigNativeFixture(t)
	d.Root = repo // Keep the independently measured approved ancestor.
	w, m := New(home), NewMutable(home)
	for _, path := range []string{".npmrc", "nested/.NPMRC"} {
		before := "repository-marker=before\n"
		receipt, err := m.Mutate(context.Background(), repositoryConfigNativeMutation(d, mutation.Write{RelativePath: path, Content: before}))
		if err != nil || receipt == nil {
			t.Fatal("repository config creation refused", err)
		}
		read, err := w.Read(context.Background(), store.ReadRequest{Workspace: d, RelativePath: path})
		if err != nil || read.Text != before {
			t.Fatal("repository read failed", err)
		}
		listed, err := w.List(context.Background(), store.ListRequest{Workspace: d, RelativePath: filepath.Dir(path)})
		if err != nil || !slices.Contains(listed.Entries, filepath.Base(path)) {
			t.Fatal("repository config not listed", err)
		}
		searched, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: path, Pattern: "repository-marker"})
		if err != nil || len(searched.Matches) != 1 || searched.Matches[0].Path != path {
			t.Fatal("repository config not searched", err)
		}
		receipt, err = m.Mutate(context.Background(), repositoryConfigNativeMutation(d, mutation.Edit{RelativePath: path, ExpectedSHA256: read.SHA256, Edits: []mutation.TextEdit{{OldText: "before", NewText: "after"}}}))
		if err != nil || receipt == nil {
			t.Fatal("repository config edit refused", err)
		}
		read, err = w.Read(context.Background(), store.ReadRequest{Workspace: d, RelativePath: path})
		if err != nil || read.Text != "repository-marker=after\n" {
			t.Fatal("repository config edit not retained", err)
		}
	}
}

// The digest of a read is the one an edit is guarded by: it covers the mark and
// every line ending, and an edit of changed bytes is a conflict.
func TestReadDigestGuardsAnEditNative(t *testing.T) {
	d := fixture(t)
	put(t, d, "note.md", []byte("\ufeffbefore\r\nkeep\n"))
	w, m := New(d.Root+"-home"), NewMutable(d.Root+"-home")
	read, err := w.Read(context.Background(), store.ReadRequest{Workspace: d, RelativePath: "note.md"})
	if err != nil {
		t.Fatal(err)
	}
	edit := repositoryConfigNativeMutation(d, mutation.Edit{RelativePath: "note.md", ExpectedSHA256: read.SHA256, Edits: []mutation.TextEdit{{OldText: "before", NewText: "after"}}})
	for _, first := range []bool{true, false} {
		receipt, err := m.Mutate(context.Background(), edit)
		if first && (err != nil || *receipt.BeforeSHA256 != read.SHA256) {
			t.Fatal("edit refused", err)
		}
		if !first {
			expectCode(t, err, "WORKSPACE_MUTATION_CONFLICT")
		}
		if raw, err := os.ReadFile(filepath.Join(d.Root, "note.md")); err != nil || string(raw) != "\ufeffafter\r\nkeep\n" {
			t.Fatalf("%q %v", raw, err)
		}
	}
}

// The stores of the agents follow the owner's approval, below the home folder
// and as roots of their own. The home is synthetic.
func TestAgentStoresNativeReadListSearchCreateEdit(t *testing.T) {
	for _, name := range []string{".codex", ".claude"} {
		for _, direct := range []bool{false, true} {
			t.Run(name+"/"+strconv.FormatBool(direct), func(t *testing.T) {
				d := fixture(t)
				w, m := New(d.Root), NewMutable(d.Root)
				if err := os.Mkdir(filepath.Join(d.Root, name), 0700); err != nil {
					t.Fatal(err)
				}
				put(t, d, name+"/marker.txt", []byte("marker before\n"))
				folder, prefix := name, name+"/"
				if direct {
					d.Root = filepath.Join(d.Root, name)
					folder, prefix = ".", ""
				}
				path := prefix + "marker.txt"
				read, err := w.Read(context.Background(), store.ReadRequest{Workspace: d, RelativePath: path})
				if err != nil || read.Text != "marker before\n" {
					t.Fatal("read", err)
				}
				listed, err := w.List(context.Background(), store.ListRequest{Workspace: d, RelativePath: folder})
				if err != nil || !slices.Equal(listed.Entries, []string{"marker.txt"}) {
					t.Fatal("list", listed, err)
				}
				found, err := w.Search(context.Background(), store.SearchRequest{Workspace: d, RelativePath: ".", Pattern: "marker"})
				if err != nil || len(found.Matches) != 1 || found.Matches[0].Path != path {
					t.Fatal("search", found, err)
				}
				edit := mutation.Edit{RelativePath: path, ExpectedSHA256: read.SHA256, Edits: []mutation.TextEdit{{OldText: "before", NewText: "after"}}}
				for _, op := range []mutation.Operation{mutation.Write{RelativePath: prefix + "new.txt", Content: "new"}, edit} {
					if _, err := m.Mutate(context.Background(), repositoryConfigNativeMutation(d, op)); err != nil {
						t.Fatal(op.Kind(), err)
					}
				}
				d.DeniedPaths = []string{path}
				if _, err = w.Read(context.Background(), store.ReadRequest{Workspace: d, RelativePath: path}); err == nil {
					t.Fatal("an excluded file was read")
				}
				edit.ExpectedSHA256 = payloadHash([]byte("marker after\n"))
				_, err = m.Mutate(context.Background(), repositoryConfigNativeMutation(d, edit))
				expectCode(t, err, "WORKSPACE_PATH_REFUSED")
			})
		}
	}
}
