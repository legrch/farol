package computerroot_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	testplan "github.com/legrch/farol/apps/engine/modules/computer/domain/plan"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
)

type selfTestReadNative struct {
	computerstore.Files
	calls int
	after func()
}

// slotServes makes native the files of the open slot, as if the connector had
// been opened over it. The root keeps the files it had.
func slotServes(t *testing.T, s *computerConnector, native computerstore.Files) {
	t.Helper()
	parts := connectorSlotHandle(t, s).Attachment()
	parts.Route.Workspace, parts.Scratch = native, native
}

func TestSelfTestReadFilePolicyComposition(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owners, err := filesystem.NewPolicyReaders(root + "-home")
	if err != nil {
		t.Fatal(err)
	}
	const run = "00000000-0000-4000-8000-000000000001"
	leaf := state.ScratchPath(run)
	dir, file := filepath.Join(root, leaf), filepath.Join(root, leaf, "check.txt")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(selfTestFileAfter), 0600); err != nil {
		t.Fatal(err)
	}
	identity := func(path string) state.DirectoryIdentity {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		st := info.Sys().(*syscall.Stat_t)
		return state.DirectoryIdentity{Device: strconv.FormatUint(uint64(st.Dev), 10), Inode: strconv.FormatUint(st.Ino, 10)}
	}
	rootID, dirID, fileID := identity(root), identity(dir), identity(file)
	binding := computerstore.ScratchReadBinding{RunID: run, Directory: dirID, File: fileID, DirectoryHold: &fileWorkspaceHold{}, FileHold: &fileWorkspaceHold{}}
	for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		request := computerstore.ReadRequest{Workspace: computerstore.Descriptor{WorkspaceID: "work", Root: root, ApprovedRoot: port.Root{Path: root, Device: rootID.Device, Inode: rootID.Inode}, FilePolicy: policy}, RelativePath: leaf + "/check.txt"}
		out, err := owners.ReadScratch(context.Background(), request, binding)
		if err != nil || out == nil || out.Text != selfTestFileAfter {
			t.Fatal("selected file policy did not read", policy, out, err)
		}
	}
}

func TestSelfTestReadKeepsCustodyUntilCancelledCallReturns(t *testing.T) {
	s, run, _, _ := selfTestFileFixture(t)
	editRun(run, func(f *selftestsvc.RunFixture) { f.ScratchIdentity = state.DirectoryIdentity{Device: "1", Inode: "10"} })
	editRun(run, func(f *selftestsvc.RunFixture) { f.ScratchCustody = &fileWorkspaceHold{} })
	editRun(run, func(f *selftestsvc.RunFixture) {
		f.FixtureFileIdentity = state.DirectoryIdentity{Device: "1", Inode: "20"}
	})
	editRun(run, func(f *selftestsvc.RunFixture) { f.FixtureCustody = &fileWorkspaceHold{} })
	editRun(run, func(f *selftestsvc.RunFixture) { f.FixtureFileHash = selfTestFileHash(selfTestFileAfter) })
	editRun(run, func(f *selftestsvc.RunFixture) { f.FixtureEditStarted, f.FixtureOperation = true, "original-edit" })
	entered, release := make(chan struct{}), make(chan struct{})
	native := &selfTestReadNative{Files: s.root.native, after: func() { close(entered); <-release }}
	slotServes(t, s, native)
	readDone := make(chan struct{})
	slot := connectorSlotHandle(t, s)
	go func() {
		_ = selfTestPlanFor(s, slot, run.Workspace(), testplan.IDs{Run: run.Operation()}, run).WorkspaceCheck(context.Background(), "read", "read-call")
		close(readDone)
	}()
	<-entered
	s.mutations().closeSelfTestStageAdmission()
	joined := make(chan struct{})
	waiting := make(chan struct{})
	go func() { close(waiting); s.mutations().waitSelfTestStage(); close(joined) }()
	<-waiting
	select {
	case <-joined:
		t.Fatal("released custody while read was active")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-joined:
	case <-time.After(time.Second):
		t.Fatal("cancelled read did not join")
	}
	<-readDone
}

func (n *selfTestReadNative) ReadScratch(_ context.Context, request computerstore.ReadRequest, binding computerstore.ScratchReadBinding) (*computerstore.ReadResponse, error) {
	n.calls++
	if request.RelativePath != state.ScratchPath(binding.RunID)+"/check.txt" || binding.DirectoryHold.Check(binding.Directory) != nil || binding.FileHold.Check(binding.File) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	if n.after != nil {
		n.after()
	}
	return &computerstore.ReadResponse{Text: selfTestFileAfter, Bytes: uint64(len(selfTestFileAfter)), SHA256: selfTestFileHash(selfTestFileAfter)}, nil
}

// The self-test reads the files its slot serves, also after the root was given
// others: it speaks for the producer the connector uses.
func TestSelfTestReadsTheFilesOfItsSlot(t *testing.T) {
	s, _, _, _ := selfTestFileFixture(t)
	parts := connectorSlotHandle(t, s).Attachment()
	served := s.root.native
	if served == nil || parts.Scratch != computerstore.ScratchReader(served) || parts.Route.Workspace != computerstore.Workspace(served) {
		t.Fatal("a slot over two workspaces", parts.Scratch, parts.Route.Workspace)
	}
	s.root.native = &selfTestReadNative{Files: served}
	handle := connectorSlotHandle(t, s).Attachment()
	native, scratch := handle.Route.Workspace, handle.Scratch
	if native != computerstore.Workspace(served) || scratch != computerstore.ScratchReader(served) {
		t.Fatal("the slot follows the root", native, scratch)
	}
}

// Real connector and authority owners, injected native workspace and journal.
// Native custody is separately tested on a disposable filesystem.
func TestSelfTestReadUsesCurrentLeaseAndOriginalCustody(t *testing.T) {
	for _, scenario := range []string{"success", "withdraw", "missing-custody"} {
		t.Run(scenario, func(t *testing.T) {
			s, run, _, _ := selfTestFileFixture(t)
			editRun(run, func(f *selftestsvc.RunFixture) { f.ScratchIdentity = state.DirectoryIdentity{Device: "1", Inode: "10"} })
			editRun(run, func(f *selftestsvc.RunFixture) { f.ScratchCustody = &fileWorkspaceHold{} })
			editRun(run, func(f *selftestsvc.RunFixture) {
				f.FixtureFileIdentity = state.DirectoryIdentity{Device: "1", Inode: "20"}
			})
			editRun(run, func(f *selftestsvc.RunFixture) { f.FixtureCustody = &fileWorkspaceHold{} })
			editRun(run, func(f *selftestsvc.RunFixture) { f.FixtureFileHash = selfTestFileHash(selfTestFileAfter) })
			editRun(run, func(f *selftestsvc.RunFixture) { f.FixtureEditStarted, f.FixtureOperation = true, "original-edit" })
			native := &selfTestReadNative{Files: s.root.native}
			slotServes(t, s, native)
			if scenario == "withdraw" {
				guard := connectorSlotHandle(t, s).Attachment().Guard
				native.after = guard.Close
			}
			if scenario == "missing-custody" {
				editRun(run, func(f *selftestsvc.RunFixture) { f.FixtureCustody = nil })
			}
			out := selfTestPlanFor(s, connectorSlotHandle(t, s), run.Workspace(), testplan.IDs{Run: run.Operation()}, run).WorkspaceCheck(context.Background(), "read", "read-call")
			if scenario == "success" {
				if out.Status != "pass" || native.calls != 1 {
					t.Fatal("current read failed", out)
				}
			} else if out.Status == "pass" || (scenario == "missing-custody" && native.calls != 0) {
				t.Fatal("unqualified read disclosed", out, native.calls)
			}
			if runState(run).Active {
				t.Fatal("read did not release run fence")
			}
		})
	}
}
