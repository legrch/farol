package filesystem

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
)

type testScratchFileHold struct {
	closed   int
	closeErr error
}

func (h *testScratchFileHold) Check(mutation.DirectoryIdentity) error {
	if h.closed != 0 {
		return errors.New("custody closed")
	}
	return nil
}
func (h *testScratchFileHold) Close() error { h.closed++; return h.closeErr }

type testHeldMutation struct {
	mutationFS
	hold *testScratchFileHold
}

func (h testHeldMutation) holdScratchFile(int, fileVersion) (store.ScratchFileCustody, error) {
	return h.hold, nil
}

func TestScratchMutationLostPublicationClosesOriginalFileHold(t *testing.T) {
	m, f := fakeMutable()
	hold := &testScratchFileHold{}
	m.fs = testHeldMutation{mutationFS: f, hold: hold}
	id := "00000000-0000-4000-8000-000000000001"
	leaf := mutation.ScratchPath(id)
	dir := f.directory(0700)
	f.work.children[leaf] = dir
	b := mutation.ScratchCleanupBinding{Creation: mutation.Binding{Identity: mutation.Identity{Scope: mutation.ScopeOwnerSettings, OperationID: id, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", RequestDigest: strings.Repeat("a", 64), RelativePath: leaf, Scratch: mutation.ScratchBinding{RunID: id, Root: "/work", Leaf: leaf, RootIdentity: mutation.DirectoryIdentity{Device: "7", Inode: "2"}, ExpectedInventory: mutation.EmptyScratchInventory}}, Directory: mutation.DirectoryIdentity{Device: "7", Inode: strconv.FormatUint(dir.v.ino, 10)}}
	r := fakeRequest(mutation.Write{RelativePath: leaf + "/check.txt", Content: "new"})
	r.ScratchDirectoryHold = &testScratchFileHold{}
	r.HoldScratchFile = true
	r.WithPublication = func(_ context.Context, publish func() error) error {
		if err := publish(); err != nil {
			return err
		}
		return errors.New("lost acknowledgement")
	}
	out, err := m.MutateScratch(context.Background(), r, b)
	nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if out != nil || f.links != 1 || hold.closed != 1 {
		t.Fatal("lost publication leaked or repeated its original hold", out, f.links, hold.closed)
	}
}

func TestScratchMutationUnconfirmedHoldClosePreservesCandidate(t *testing.T) {
	m, f := fakeMutable()
	hold := &testScratchFileHold{closeErr: errors.New("unconfirmed close")}
	m.fs = testHeldMutation{mutationFS: f, hold: hold}
	id := "00000000-0000-4000-8000-000000000001"
	leaf := mutation.ScratchPath(id)
	dir := f.directory(0700)
	f.work.children[leaf] = dir
	b := mutation.ScratchCleanupBinding{Creation: mutation.Binding{Identity: mutation.Identity{Scope: mutation.ScopeOwnerSettings, OperationID: id, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", RequestDigest: strings.Repeat("a", 64), RelativePath: leaf, Scratch: mutation.ScratchBinding{RunID: id, Root: "/work", Leaf: leaf, RootIdentity: mutation.DirectoryIdentity{Device: "7", Inode: "2"}, ExpectedInventory: mutation.EmptyScratchInventory}}, Directory: mutation.DirectoryIdentity{Device: "7", Inode: strconv.FormatUint(dir.v.ino, 10)}}
	r := fakeRequest(mutation.Write{RelativePath: leaf + "/check.txt", Content: "new"})
	r.ScratchDirectoryHold = &testScratchFileHold{}
	r.HoldScratchFile = true
	r.WithPublication = func(context.Context, func() error) error { return errors.New("guard refusal") }
	out, err := m.MutateScratch(context.Background(), r, b)
	nativeCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	stage := dir.children[".farol-mutation-0123456789abcdef"]
	if out != nil || hold.closed != 1 || f.unlinks != 0 || stage == nil || stage.children["candidate"] == nil {
		t.Fatal("uncertain close allowed cleanup", out, hold.closed, f.unlinks)
	}
}

// An injected descriptor/inode model; this is not native filesystem evidence.
func TestScratchMutationPinsOriginalParentAndNeverCreatesIt(t *testing.T) {
	for _, mode := range []string{"exact", "missing", "replaced", "symlink", "permissions", "displaced before publication", "wrong path"} {
		t.Run(mode, func(t *testing.T) {
			m, f := fakeMutable()
			id := "00000000-0000-4000-8000-000000000001"
			leaf := mutation.ScratchPath(id)
			original := f.directory(0700)
			f.work.children[leaf] = original
			b := mutation.ScratchCleanupBinding{Creation: mutation.Binding{Identity: mutation.Identity{Scope: mutation.ScopeOwnerSettings, OperationID: id, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", RequestDigest: strings.Repeat("a", 64), RelativePath: leaf, Scratch: mutation.ScratchBinding{RunID: id, Root: "/work", Leaf: leaf, RootIdentity: mutation.DirectoryIdentity{Device: "7", Inode: "2"}, ExpectedInventory: mutation.EmptyScratchInventory}}, Directory: mutation.DirectoryIdentity{Device: "7", Inode: strconv.FormatUint(original.v.ino, 10)}}
			r := fakeRequest(mutation.Write{RelativePath: leaf + "/check.txt", Content: "new"})
			r.ScratchDirectoryHold = &testScratchFileHold{}
			switch mode {
			case "missing":
				delete(f.work.children, leaf)
			case "replaced":
				f.work.children[leaf] = f.directory(0700)
			case "symlink":
				f.work.children[leaf] = f.node(unix.S_IFLNK | 0777)
			case "permissions":
				original.v.mode = unix.S_IFDIR | 0755
			case "wrong path":
				r.Operation = mutation.Write{RelativePath: "elsewhere/check.txt", Content: "new"}
			case "displaced before publication":
				checks := 0
				r.BeforePublish = func(context.Context) error {
					checks++
					if checks == 2 {
						f.work.children[leaf] = f.directory(0700)
					}
					return nil
				}
			}
			out, err := m.MutateScratch(context.Background(), r, b)
			if mode == "exact" {
				if err != nil || out == nil || f.links != 1 || string(original.children["check.txt"].data) != "new" {
					t.Fatalf("create %#v %v", out, err)
				}
			} else if err == nil || out != nil || f.links != 0 || f.swaps != 0 || f.mkdirs != 0 {
				t.Fatalf("unbound parent published: %#v %v", out, err)
			}
			if len(f.handles) != 0 {
				t.Fatal("descriptor leak")
			}
		})
	}
}

func TestScratchMutationEditRequiresOriginalFileIdentity(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		t.Run(strconv.FormatBool(replaced), func(t *testing.T) {
			m, f := fakeMutable()
			id := "00000000-0000-4000-8000-000000000001"
			leaf := mutation.ScratchPath(id)
			dir := f.directory(0700)
			f.work.children[leaf] = dir
			b := mutation.ScratchCleanupBinding{Creation: mutation.Binding{Identity: mutation.Identity{Scope: mutation.ScopeOwnerSettings, OperationID: id, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", RequestDigest: strings.Repeat("a", 64), RelativePath: leaf, Scratch: mutation.ScratchBinding{RunID: id, Root: "/work", Leaf: leaf, RootIdentity: mutation.DirectoryIdentity{Device: "7", Inode: "2"}, ExpectedInventory: mutation.EmptyScratchInventory}}, Directory: mutation.DirectoryIdentity{Device: "7", Inode: strconv.FormatUint(dir.v.ino, 10)}}
			path := leaf + "/check.txt"
			create := fakeRequest(mutation.Write{RelativePath: path, Content: "old"})
			create.ScratchDirectoryHold = &testScratchFileHold{}
			created, err := m.MutateScratch(context.Background(), create, b)
			if err != nil || created == nil || !created.ScratchFile.Valid() {
				t.Fatalf("creation %#v %v", created, err)
			}
			if replaced {
				dir.children["check.txt"] = f.file("old")
			}
			request := fakeRequest(mutation.Edit{RelativePath: path, ExpectedSHA256: payloadHash([]byte("old")), Edits: []mutation.TextEdit{{OldText: "old", NewText: "new"}}})
			request.ScratchExpectedFile = &created.ScratchFile
			request.ScratchDirectoryHold = create.ScratchDirectoryHold
			request.ScratchPreviousFile = &testScratchFileHold{}
			result, err := m.MutateScratch(context.Background(), request, b)
			if replaced {
				if err == nil || result != nil || string(dir.children["check.txt"].data) != "old" || f.swaps != 0 {
					t.Fatal("same-content replacement edited")
				}
			} else if err != nil || result == nil || !result.ScratchFile.Valid() || result.ScratchFile == created.ScratchFile || string(dir.children["check.txt"].data) != "new" {
				t.Fatalf("edit %#v %v", result, err)
			}
		})
	}
}

func TestScratchMutationRejectsLostCustodyBeforePublication(t *testing.T) {
	for _, mode := range []string{"missing directory", "closed directory", "closed file"} {
		t.Run(mode, func(t *testing.T) {
			m, f := fakeMutable()
			id := "00000000-0000-4000-8000-000000000001"
			leaf := mutation.ScratchPath(id)
			dir := f.directory(0700)
			f.work.children[leaf] = dir
			b := mutation.ScratchCleanupBinding{Creation: mutation.Binding{Identity: mutation.Identity{Scope: mutation.ScopeOwnerSettings, OperationID: id, OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, WorkspaceID: "work", RequestDigest: strings.Repeat("a", 64), RelativePath: leaf, Scratch: mutation.ScratchBinding{RunID: id, Root: "/work", Leaf: leaf, RootIdentity: mutation.DirectoryIdentity{Device: "7", Inode: "2"}, ExpectedInventory: mutation.EmptyScratchInventory}}, Directory: mutation.DirectoryIdentity{Device: "7", Inode: strconv.FormatUint(dir.v.ino, 10)}}
			directory := &testScratchFileHold{}
			create := fakeRequest(mutation.Write{RelativePath: leaf + "/check.txt", Content: "old"})
			create.ScratchDirectoryHold = directory
			if mode == "missing directory" {
				create.ScratchDirectoryHold = nil
				if out, err := m.MutateScratch(context.Background(), create, b); err == nil || out != nil || f.links != 0 {
					t.Fatal("missing custody admitted")
				}
				return
			}
			if mode == "closed directory" {
				create.WithPublication = func(_ context.Context, publish func() error) error {
					_ = directory.Close()
					return publish()
				}
				if out, err := m.MutateScratch(context.Background(), create, b); err == nil || out != nil || f.links != 0 {
					t.Fatal("lost directory custody admitted")
				}
				return
			}
			created, err := m.MutateScratch(context.Background(), create, b)
			if err != nil {
				t.Fatal(err)
			}
			file := &testScratchFileHold{}
			edit := fakeRequest(mutation.Edit{RelativePath: leaf + "/check.txt", ExpectedSHA256: payloadHash([]byte("old")), Edits: []mutation.TextEdit{{OldText: "old", NewText: "new"}}})
			edit.ScratchDirectoryHold, edit.ScratchPreviousFile, edit.ScratchExpectedFile = directory, file, &created.ScratchFile
			edit.WithPublication = func(_ context.Context, publish func() error) error { _ = file.Close(); return publish() }
			if out, err := m.MutateScratch(context.Background(), edit, b); err == nil || out != nil || f.swaps != 0 || string(dir.children["check.txt"].data) != "old" {
				t.Fatal("lost file custody admitted")
			}
		})
	}
}

// These tests use only the in-memory mutationFS model, not native filesystem evidence.
type directoryProbeFS struct {
	*fakeMutationFS
	probeErr error
}

func (f directoryProbeFS) lstat(parent int, name string) (fileVersion, error) {
	if f.probeErr != nil {
		return fileVersion{}, f.probeErr
	}
	return f.fakeMutationFS.lstat(parent, name)
}

func TestMutationDirectoryPureFailedOpenClassification(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mode     uint32
		openErr  error
		probeErr error
		code     string
	}{
		{name: "symlink ENOTDIR", mode: unix.S_IFLNK | 0777, openErr: unix.ENOTDIR, code: "WORKSPACE_PATH_REFUSED"},
		{name: "symlink wrapped ENOTDIR", mode: unix.S_IFLNK | 0777, openErr: fmt.Errorf("open: %w", unix.ENOTDIR), code: "WORKSPACE_PATH_REFUSED"},
		{name: "symlink ELOOP", mode: unix.S_IFLNK | 0777, openErr: unix.ELOOP, code: "WORKSPACE_PATH_REFUSED"},
		{name: "missing", code: "WORKSPACE_NOT_FOUND"},
		{name: "regular file ENOTDIR", mode: unix.S_IFREG | 0644, code: "WORKSPACE_NOT_FOUND"},
		{name: "probe failed", openErr: unix.ENOTDIR, probeErr: unix.EACCES, code: "WORKSPACE_NOT_FOUND"},
		{name: "directory appeared after failed open", mode: unix.S_IFDIR | 0700, openErr: unix.ENOTDIR, code: "WORKSPACE_NOT_FOUND"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeMutationFS()
			if tc.mode != 0 {
				f.work.children["child"] = f.node(tc.mode)
			}
			opens := 0
			f.openFault = func(_ int, name string, flags int) error {
				opens++
				if name != "child" || flags != unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC {
					t.Fatalf("unexpected directory open: %q flags=%#x", name, flags)
				}
				return tc.openErr
			}
			parent := f.handle(f.work)
			defer f.close(parent)
			walk := mutationWalk{fs: directoryProbeFS{fakeMutationFS: f, probeErr: tc.probeErr}}
			defer walk.close()
			fd, err := walk.add(parent, "child")
			var failure *authority.Failure
			if !errors.As(err, &failure) || failure.Code != tc.code || failure.Retry != "never" {
				t.Fatalf("got %v; want %s/never", err, tc.code)
			}
			if fd != -1 || len(walk.pins) != 0 || len(f.handles) != 1 || opens != 1 {
				t.Fatalf("failed open accepted or retried: fd=%d pins=%d handles=%d opens=%d", fd, len(walk.pins), len(f.handles), opens)
			}
		})
	}
}

func TestMutationDirectoryPureSymlinkRefusalHasNoEffects(t *testing.T) {
	for _, root := range []bool{true, false} {
		t.Run(fmt.Sprintf("root=%t", root), func(t *testing.T) {
			m, f := fakeMutable()
			request := fakeRequest(mutation.Write{RelativePath: "alias/note.md", Content: "new"})
			name := "alias"
			if root {
				name = "work"
				f.rootNode.children[name] = f.node(unix.S_IFLNK | 0777)
			} else {
				f.work.children[name] = f.node(unix.S_IFLNK | 0777)
			}
			f.openFault = func(_ int, child string, _ int) error {
				if child == name {
					return unix.ENOTDIR
				}
				return nil
			}
			receipt, err := m.Mutate(context.Background(), request)
			var failure *authority.Failure
			if !errors.As(err, &failure) || failure.Code != "WORKSPACE_PATH_REFUSED" || failure.Retry != "never" {
				t.Fatalf("got %v; want WORKSPACE_PATH_REFUSED/never", err)
			}
			if receipt != nil || f.mkdirs != 0 || f.links != 0 || f.swaps != 0 || f.unlinks != 0 || len(f.handles) != 0 {
				t.Fatal("refused directory traversal had effects or leaked descriptors")
			}
		})
	}
}
