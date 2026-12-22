//go:build darwin || linux

package container

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	computerrepo "github.com/legrch/farol/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/transport/desktop"
	"golang.org/x/sys/unix"
)

type scratchCustodyCloseFailure struct {
	computerstore.ScratchDirectoryCustody
}

// The test injects a connector journal terminal after native file publication.
// It exercises the real profile, journal, cleanup owner and filesystem, but
// does not qualify live connector execution or Shell.
func TestNativeScratchFileCleanupJoinsJournalAndCustody(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	run, err := viewMutations(runtime.mutations).beginSelfTestRun(context.Background(), id, ws)
	if err != nil {
		t.Fatal(err)
	}
	created, err := viewMutations(runtime.mutations).createSelfTestScratchForRun(context.Background(), run, id, ws, publication)
	if err != nil || created == nil || created.Receipt == nil {
		t.Fatal("create", created, err)
	}
	owner := viewMutations(runtime.mutations).computer
	creationID := state.Identity{Scope: state.ScopeOwnerSettings, OperationID: id, OwnerID: owner.ownerID, ProfileID: owner.peer.ProfileId, ComputerID: owner.computerID}
	creation, err := viewMutations(runtime.mutations).dependencies.Repository.Load(context.Background(), creationID)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err := state.NewScratchCleanup(creation)
	if err != nil {
		t.Fatal(err)
	}
	var rootStat unix.Stat_t
	if err := unix.Lstat(workspace, &rootStat); err != nil {
		t.Fatal(err)
	}
	root := port.Root{Path: workspace, Device: strconv.FormatUint(uint64(rootStat.Dev), 10), Inode: strconv.FormatUint(rootStat.Ino, 10)}
	native, ok := viewMutations(runtime.mutations).dependencies.Native.(computerstore.ScratchBoundMutableWorkspace)
	if !ok {
		t.Fatal("scratch native unavailable")
	}
	path := created.Scratch.Leaf + "/check.txt"
	receipt, err := native.MutateScratch(context.Background(), computerstore.MutationRequest{Workspace: computerstore.MutationDescriptor{WorkspaceID: ws, Root: workspace, ApprovedRoot: root}, Operation: state.Write{RelativePath: path, Content: selfTestFileBefore}, ScratchDirectoryHold: runState(run).ScratchCustody, HoldScratchFile: true, BeforePublish: func(context.Context) error { return nil }, WithPublication: func(_ context.Context, fn func() error) error { return fn() }}, cleanup.Binding())
	if err != nil || receipt == nil || receipt.ScratchFileHold == nil {
		t.Fatal("file publication", receipt, err)
	}
	t.Cleanup(func() {
		if runState(run).FixtureCustody != nil {
			_ = runState(run).FixtureCustody.Close()
		}
	})
	fileID := state.Identity{Scope: state.ScopeConnector, OperationID: "test-file-op", OwnerID: owner.ownerID, ProfileID: owner.peer.ProfileId, ComputerID: owner.computerID}
	b := state.Binding{Identity: fileID, ComputerGeneration: created.ComputerGeneration, WorkspaceID: ws, RelativePath: path, RequestDigest: strings.Repeat("b", 64), Connector: state.ConnectorOrigin{BuildID: "build", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 2, SessionID: "session", TaskID: "task", ParticipantID: "participant", TurnID: "turn", CallID: "call", TaskEpoch: 3, Generation: 4, Operation: state.WriteKind}}
	prepared, err := state.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	admission, err := viewMutations(runtime.mutations).dependencies.Repository.Admit(context.Background(), prepared)
	if err != nil || admission.Status != computerrepo.MutationAdmitted {
		t.Fatal("admit file", err)
	}
	terminal, err := prepared.Complete(state.Receipt{Operation: state.WriteKind, RelativePath: path, Bytes: receipt.Bytes, AfterSHA256: receipt.AfterSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if err := viewMutations(runtime.mutations).dependencies.Repository.Save(context.Background(), terminal); err != nil {
		t.Fatal(err)
	}
	editRun(run, func(f *selftestsvc.RunFixture) {
		f.FixtureWriteStarted, f.FixtureCustody, f.FixtureFileIdentity, f.FixtureFileHash, f.FixtureOperation = true, receipt.ScratchFileHold, receipt.ScratchFile, receipt.AfterSHA256, fileID.OperationID
	})
	loaded, err := viewMutations(runtime.mutations).dependencies.Repository.Load(context.Background(), fileID)
	if err != nil || loaded == nil {
		t.Fatal("load file", err)
	}
	witness, err := state.NewScratchFileInventory(creation, loaded, receipt.ScratchFile)
	if err != nil || witness == nil {
		t.Fatal("file witness", err)
	}
	if _, ok := viewMutations(runtime.mutations).dependencies.Native.(computerstore.ScratchFileCleanupWorkspace); !ok {
		t.Fatalf("missing file cleanup port: %T", viewMutations(runtime.mutations).dependencies.Native)
	}
	if _, ok := viewMutations(runtime.mutations).dependencies.Repository.(computerrepo.ScratchFileCleanupRepository); !ok {
		t.Fatalf("missing file cleanup repository: %T", viewMutations(runtime.mutations).dependencies.Repository)
	}
	cleaned, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication)
	if err != nil || cleaned == nil || cleaned.Phase != "completed" || cleaned.Publication != "durable" || viewMutations(runtime.mutations).staging().Run() != nil {
		t.Fatal("cleanup", cleaned, err)
	}
	if _, err := os.Lstat(filepath.Join(workspace, created.Scratch.Leaf)); !os.IsNotExist(err) {
		t.Fatal("scratch remains", err)
	}
	if observed, err := viewMutations(runtime.mutations).dependencies.Repository.Load(context.Background(), fileID); err != nil || observed == nil || observed.Phase() != state.Completed || observed.Receipt().AfterSHA256 != receipt.AfterSHA256 {
		t.Fatal("original history changed", err)
	}
	if _, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication); err == nil {
		t.Fatal("cleanup repeated")
	}
}

func (f scratchCustodyCloseFailure) Close() error {
	return errors.Join(f.ScratchDirectoryCustody.Close(), errors.New("synthetic close failure"))
}

// Actual native profile, owner approval, journal, staging descriptor and
// filesystem publication in a disposable fixture. No Shell, UI or provider.
func TestNativeScratchOwnerPublishesOnceAndObservesAfterReopen(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	viewMutations(runtime.mutations).fixture().State().Reserved = true
	viewMutations(runtime.mutations).computer.effects.Lock()
	refused := make(chan bool, 1)
	go func() {
		result, err := viewMutations(runtime.mutations).createSelfTestScratch(context.Background(), id, ws, publication)
		refused <- err != nil && result == nil
	}()
	select {
	case ok := <-refused:
		viewMutations(runtime.mutations).computer.effects.Unlock()
		if !ok || viewMutations(runtime.mutations).fixture().Records()[id] != nil {
			t.Fatal("recovery reservation admitted scratch")
		}
	case <-time.After(time.Second):
		viewMutations(runtime.mutations).computer.effects.Unlock()
		<-refused
		t.Fatal("scratch waited on recovery effects")
	}
	viewMutations(runtime.mutations).fixture().State().Reserved = false
	// A prior unconfirmed attempt must not admit another filesystem effect.
	viewMutations(runtime.mutations).fixture().Put("earlier", &settingsMutationOperation{Pending: true, Stage: selftestsvc.AttemptFixture{}.Attempt()})
	if result, err := viewMutations(runtime.mutations).createSelfTestScratch(context.Background(), id, ws, publication); err == nil || result != nil || viewMutations(runtime.mutations).fixture().Records()[id] != nil {
		t.Fatal("unconfirmed previous operation admitted a scratch attempt")
	}
	viewMutations(runtime.mutations).fixture().Delete("earlier") // Only the test's synthetic ledger entry.
	result, err := viewMutations(runtime.mutations).createSelfTestScratch(context.Background(), id, ws, publication)
	if err != nil || result == nil || result.Phase != string(state.Completed) || result.Publication != "durable" || result.Receipt == nil || !result.Receipt.Directory.Valid() {
		t.Fatalf("scratch: %#v %v ledger-entries=%d scratch-admitted=%v", result, err, len(viewMutations(runtime.mutations).fixture().Records()), viewMutations(runtime.mutations).fixture().Records()[id] != nil)
	}
	if _, err := os.Stat(filepath.Join(workspace, result.Scratch.Leaf)); err != nil {
		t.Fatal(err)
	}
	if repeated, err := viewMutations(runtime.mutations).createSelfTestScratch(context.Background(), id, ws, publication); err == nil || repeated != nil {
		t.Fatal("original operation repeated")
	}
	if _, err := viewMutations(runtime.mutations).observeSelfTestScratch(context.Background(), id, "another-workspace", result.ComputerGeneration); err == nil {
		t.Fatal("observation accepted a different workspace")
	}
	if _, err := viewMutations(runtime.mutations).observeSelfTestScratch(context.Background(), id, ws, result.ComputerGeneration+1); err == nil {
		t.Fatal("observation accepted a different generation")
	}
	observed, err := viewMutations(runtime.mutations).observeSelfTestScratch(context.Background(), id, ws, result.ComputerGeneration)
	if err != nil || observed.Phase != result.Phase || observed.Scratch != result.Scratch || observed.Receipt.Directory != result.Receipt.Directory {
		t.Fatalf("original observation: %#v %v", observed, err)
	}
	terminal := preparedTerminal(t, runtime)
	if err := recordNativeTerminal(context.Background(), launch.Profile, terminal, func(_ wire.CoreRetirementAcknowledged) error { return nil }); err != nil {
		t.Fatal(err)
	}
	launch.StoreMode = "open"
	launch.HostLifetimeID, launch.ChildLaunchID = "host-2", "child-2"
	launch.PreviousHostDrainConfirmed = true
	next, err := NewNativeRuntime(context.Background(), launch, "generation-2", BuildID)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	observed, err = viewMutations(next.mutations).observeSelfTestScratch(context.Background(), id, ws, result.ComputerGeneration)
	if err != nil || observed.Phase != result.Phase || observed.Scratch != result.Scratch || observed.Receipt.Directory != result.Receipt.Directory {
		t.Fatalf("reopened observation: %#v %v", observed, err)
	}
	if repeated, err := viewMutations(next.mutations).createSelfTestScratch(context.Background(), id, ws, publication); err == nil || repeated != nil {
		t.Fatal("reopened runtime repeated the original operation")
	}
	after, err := viewMutations(next.mutations).observeSelfTestScratch(context.Background(), id, ws, result.ComputerGeneration)
	if err != nil || after == nil || after.Scratch != result.Scratch || after.Receipt == nil || after.Receipt.Directory != result.Receipt.Directory {
		t.Fatalf("original record changed after refused replay: %#v %v", after, err)
	}
}

// A whole-run reservation stays held after the native creation receipt. This
// fixture contains no Shell and is removed only by its disposable test owner.
func TestNativeScratchRetainsWholeRunFenceAfterPublication(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	run, err := viewMutations(runtime.mutations).beginSelfTestRun(context.Background(), id, ws)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := viewMutations(runtime.mutations).createSelfTestScratch(context.Background(), id, ws, publication); err == nil || out != nil {
		t.Fatal("unbound creator crossed the run fence")
	}
	result, err := viewMutations(runtime.mutations).createSelfTestScratchForRun(context.Background(), run, id, ws, publication)
	if err != nil || result == nil || result.Phase != string(state.Completed) || result.Publication != "durable" {
		t.Fatal("bound native scratch failed", result, err)
	}
	if err := selftestsvc.AbandonFixture(run); err == nil {
		t.Fatal("published scratch was released without cleanup")
	}
	if viewMutations(runtime.mutations).staging().Run() != run || viewMutations(runtime.mutations).staging().StagePending() {
		t.Fatal("whole-run fence ended with staging")
	}
	observed, err := viewMutations(runtime.mutations).observeSelfTestScratch(context.Background(), id, ws, result.ComputerGeneration)
	if err != nil || observed == nil || observed.Scratch != result.Scratch || observed.Receipt == nil || result.Receipt == nil || observed.Receipt.Directory != result.Receipt.Directory {
		t.Fatal("bound run lost original result", observed, err)
	}
}

// This exercises the private run, real journal and native empty-directory
// cleanup. It does not claim Shell, ChatGPT or packaged-runtime coverage.
func TestNativeScratchRunCleansOnceAndReleasesFence(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	run, err := viewMutations(runtime.mutations).beginSelfTestRun(context.Background(), id, ws)
	if err != nil {
		t.Fatal(err)
	}
	created, err := viewMutations(runtime.mutations).createSelfTestScratchForRun(context.Background(), run, id, ws, publication)
	if err != nil || created == nil || created.Phase != "completed" || created.Publication != "durable" || created.Receipt == nil {
		t.Fatalf("create %#v %v", created, err)
	}
	custody := runState(run).ScratchCustody
	if custody == nil || custody.Check(created.Receipt.Directory) != nil {
		t.Fatal("original custody missing")
	}
	cleaned, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication)
	if err != nil || cleaned == nil || cleaned.Phase != "completed" || cleaned.Publication != "durable" {
		t.Fatalf("cleanup %#v %v", cleaned, err)
	}
	if _, err := os.Lstat(filepath.Join(workspace, created.Scratch.Leaf)); !os.IsNotExist(err) {
		t.Fatal("directory not removed", err)
	}
	if viewMutations(runtime.mutations).staging().Run() != nil {
		t.Fatal("completed cleanup retained run fence")
	}
	if custody.Check(created.Receipt.Directory) == nil {
		t.Fatal("completed cleanup leaked original descriptor")
	}
	if repeated, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication); err == nil || repeated != nil {
		t.Fatal("cleanup repeated")
	}
	observed, err := viewMutations(runtime.mutations).observeSelfTestScratch(context.Background(), id, ws, created.ComputerGeneration)
	if err != nil || observed == nil || observed.Phase != "completed" || observed.Receipt == nil || observed.Receipt.Directory != created.Receipt.Directory {
		t.Fatalf("creation history changed %#v %v", observed, err)
	}
}

func TestNativeScratchShutdownClosesHeldDirectoryWithoutDeleting(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	run, err := viewMutations(runtime.mutations).beginSelfTestRun(context.Background(), id, ws)
	if err != nil {
		t.Fatal(err)
	}
	created, err := viewMutations(runtime.mutations).createSelfTestScratchForRun(context.Background(), run, id, ws, publication)
	if err != nil || created == nil || created.Receipt == nil {
		t.Fatal("create", err)
	}
	custody := runState(run).ScratchCustody
	if custody == nil || custody.Check(created.Receipt.Directory) != nil {
		t.Fatal("missing custody")
	}
	viewMutations(runtime.mutations).closeSelfTestStageAdmission()
	viewMutations(runtime.mutations).waitSelfTestStage()
	if err := viewMutations(runtime.mutations).closeSelfTestCustody(); err != nil {
		t.Fatal(err)
	}
	if custody.Check(created.Receipt.Directory) == nil {
		t.Fatal("shutdown retained descriptor")
	}
	if _, err := os.Lstat(filepath.Join(workspace, created.Scratch.Leaf)); err != nil {
		t.Fatal("shutdown removed fixture", err)
	}
	if viewMutations(runtime.mutations).staging().Run() != run {
		t.Fatal("shutdown erased historical run")
	}
}

func TestNativeScratchCleanupRefusesLostCustody(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	run, err := viewMutations(runtime.mutations).beginSelfTestRun(context.Background(), id, ws)
	if err != nil {
		t.Fatal(err)
	}
	created, err := viewMutations(runtime.mutations).createSelfTestScratchForRun(context.Background(), run, id, ws, publication)
	if err != nil || created == nil || runState(run).ScratchCustody == nil {
		t.Fatal("create", err)
	}
	if err := runState(run).ScratchCustody.Close(); err != nil {
		t.Fatal(err)
	}
	if out, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication); err == nil || out != nil {
		t.Fatal("closed custody authorized cleanup", out, err)
	}
	if _, err := os.Lstat(filepath.Join(workspace, created.Scratch.Leaf)); err != nil {
		t.Fatal("lost custody removed fixture", err)
	}
	if viewMutations(runtime.mutations).staging().Run() != run {
		t.Fatal("lost custody released fence")
	}
}

func TestNativeScratchCleanupPersistsUnknownWhenCustodyCloseFails(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	run, err := viewMutations(runtime.mutations).beginSelfTestRun(context.Background(), id, ws)
	if err != nil {
		t.Fatal(err)
	}
	created, err := viewMutations(runtime.mutations).createSelfTestScratchForRun(context.Background(), run, id, ws, publication)
	if err != nil || created == nil || runState(run).ScratchCustody == nil {
		t.Fatal("create", err)
	}
	editRun(run, func(f *selftestsvc.RunFixture) {
		f.ScratchCustody = scratchCustodyCloseFailure{runState(run).ScratchCustody}
	})
	out, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication)
	if err != nil || out == nil || out.Phase != "outcome_unknown" || out.Publication != "durable" {
		t.Fatalf("close failure lost %#v %v", out, err)
	}
	identity := state.Identity{Scope: state.ScopeOwnerSettings, OperationID: id, OwnerID: viewMutations(runtime.mutations).computer.ownerID, ProfileID: viewMutations(runtime.mutations).computer.peer.ProfileId, ComputerID: viewMutations(runtime.mutations).computer.computerID}
	creation, err := viewMutations(runtime.mutations).dependencies.Repository.Load(context.Background(), identity)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := state.NewScratchCleanup(creation)
	if err != nil {
		t.Fatal(err)
	}
	journal := viewMutations(runtime.mutations).dependencies.Repository.(computerrepo.ScratchCleanupRepository)
	stored, err := journal.LoadScratchCleanup(context.Background(), prepared.Binding())
	if err != nil || stored == nil || stored.Phase() != state.OutcomeUnknown {
		t.Fatal("unknown not retained in journal", stored, err)
	}
	if viewMutations(runtime.mutations).staging().Run() != run {
		t.Fatal("unknown cleanup released run")
	}
	if repeated, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication); err == nil || repeated != nil {
		t.Fatal("unknown cleanup repeated")
	}
	if runState(run).ScratchCustody != nil {
		t.Fatal("uncertain close remained eligible for retry")
	}
}

func TestNativeScratchRunRetainsUnexpectedContentsAndFence(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	run, err := viewMutations(runtime.mutations).beginSelfTestRun(context.Background(), id, ws)
	if err != nil {
		t.Fatal(err)
	}
	created, err := viewMutations(runtime.mutations).createSelfTestScratchForRun(context.Background(), run, id, ws, publication)
	if err != nil || created == nil || created.Phase != "completed" {
		t.Fatalf("create %#v %v", created, err)
	}
	file := filepath.Join(workspace, created.Scratch.Leaf, "unexpected")
	if err := os.WriteFile(file, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	cleaned, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication)
	if err != nil || cleaned == nil || cleaned.Phase != "failed" {
		t.Fatalf("cleanup %#v %v", cleaned, err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "preserve" {
		t.Fatal("unexpected data changed", err)
	}
	if viewMutations(runtime.mutations).staging().Run() != run {
		t.Fatal("unconfirmed cleanup released run fence")
	}
	if repeated, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication); err == nil || repeated != nil {
		t.Fatal("unconfirmed cleanup repeated")
	}
}

// The fixture creates the test file and injects its observed identity; it
// exercises the real cleanup owner, not the connector's publication path.
func TestNativeScratchRunRetainsFileWithoutCustodyProof(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	run, err := viewMutations(runtime.mutations).beginSelfTestRun(context.Background(), id, ws)
	if err != nil {
		t.Fatal(err)
	}
	created, err := viewMutations(runtime.mutations).createSelfTestScratchForRun(context.Background(), run, id, ws, publication)
	if err != nil || created == nil || created.Phase != "completed" {
		t.Fatalf("create %#v %v", created, err)
	}
	file := filepath.Join(workspace, created.Scratch.Leaf, "check.txt")
	if err := os.WriteFile(file, []byte(selfTestFileAfter), 0600); err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	if err := unix.Lstat(file, &stat); err != nil {
		t.Fatal(err)
	}
	viewMutations(runtime.mutations).fixture().Gate().Lock()
	editRun(run, func(f *selftestsvc.RunFixture) {
		f.FixtureFileIdentity = state.DirectoryIdentity{Device: strconv.FormatUint(uint64(stat.Dev), 10), Inode: strconv.FormatUint(stat.Ino, 10)}
	})
	editRun(run, func(f *selftestsvc.RunFixture) { f.FixtureFileHash = selfTestFileHash(selfTestFileAfter) })
	viewMutations(runtime.mutations).fixture().Gate().Unlock()
	cleaned, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication)
	if err == nil || cleaned != nil {
		t.Fatalf("cleanup %#v %v", cleaned, err)
	}
	if _, err := os.Lstat(file); err != nil {
		t.Fatal("fixture not retained", err)
	}
	if viewMutations(runtime.mutations).staging().Run() != run || runState(run).CleanupStarted {
		t.Fatal("unqualified cleanup released fence")
	}
	identity := state.Identity{Scope: state.ScopeOwnerSettings, OperationID: id, OwnerID: viewMutations(runtime.mutations).computer.ownerID, ProfileID: viewMutations(runtime.mutations).computer.peer.ProfileId, ComputerID: viewMutations(runtime.mutations).computer.computerID}
	creation, err := viewMutations(runtime.mutations).dependencies.Repository.Load(context.Background(), identity)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := state.NewScratchCleanup(creation)
	if err != nil {
		t.Fatal(err)
	}
	journal, ok := viewMutations(runtime.mutations).dependencies.Repository.(computerrepo.ScratchCleanupRepository)
	if !ok {
		t.Fatal("cleanup journal unavailable")
	}
	stored, err := journal.LoadScratchCleanup(context.Background(), prepared.Binding())
	if err != nil || stored != nil {
		t.Fatal("nonempty fixture admitted empty cleanup", stored, err)
	}
}

func TestNativeScratchRunRetainsFixtureForUnverifiedTestDescendants(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	run, err := viewMutations(runtime.mutations).beginSelfTestRun(context.Background(), id, ws)
	if err != nil {
		t.Fatal(err)
	}
	created, err := viewMutations(runtime.mutations).createSelfTestScratchForRun(context.Background(), run, id, ws, publication)
	if err != nil || created == nil || created.Phase != "completed" {
		t.Fatalf("create %#v %v", created, err)
	}
	viewMutations(runtime.mutations).fixture().Gate().Lock()
	viewMutations(runtime.mutations).fixture().Put("synthetic-test-process", &settingsMutationOperation{Settled: true, Run: run.Owner(), Process: processsvc.Fixture{Publication: "durable", Result: &processsvc.TerminalResult{Intent: processsvc.Intent{Seal: processsvc.Seal{Write: false}}, Observation: processsvc.Observation{GroupCleanup: processsvc.CleanupConfirmed, DescendantCleanup: processsvc.CleanupUnverified}}}.Attempt()})
	viewMutations(runtime.mutations).fixture().Gate().Unlock()
	cleaned, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication)
	if err == nil || cleaned != nil {
		t.Fatal("cleanup accepted unverified test descendant", cleaned, err)
	}
	if _, err := os.Lstat(filepath.Join(workspace, created.Scratch.Leaf)); err != nil {
		t.Fatal("fixture removed", err)
	}
	if viewMutations(runtime.mutations).staging().Run() != run || runState(run).CleanupStarted {
		t.Fatal("refused eligibility consumed or released the run")
	}
}

func TestNativeScratchRunCloseJoinsCleanupPreflight(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	run, err := viewMutations(runtime.mutations).beginSelfTestRun(context.Background(), id, ws)
	if err != nil {
		t.Fatal(err)
	}
	created, err := viewMutations(runtime.mutations).createSelfTestScratchForRun(context.Background(), run, id, ws, publication)
	if err != nil || created == nil || created.Phase != "completed" {
		t.Fatalf("create %#v %v", created, err)
	}
	runtime.ingress.effects.Lock()
	returned := make(chan error, 1)
	go func() {
		_, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication)
		returned <- err
	}()
	deadline := time.After(time.Second)
	for {
		viewMutations(runtime.mutations).fixture().Gate().Lock()
		active := runState(run).Active
		viewMutations(runtime.mutations).fixture().Gate().Unlock()
		if active {
			break
		}
		select {
		case <-deadline:
			runtime.ingress.effects.Unlock()
			<-returned
			t.Fatal("cleanup preflight did not start")
		case <-time.After(time.Millisecond):
		}
	}
	viewMutations(runtime.mutations).closeSelfTestStageAdmission()
	joined := make(chan struct{})
	go func() { viewMutations(runtime.mutations).waitSelfTestStage(); close(joined) }()
	select {
	case <-joined:
		runtime.ingress.effects.Unlock()
		<-returned
		t.Fatal("close did not join cleanup")
	case <-time.After(20 * time.Millisecond):
	}
	runtime.ingress.effects.Unlock()
	if err := <-returned; err == nil {
		t.Fatal("cancelled cleanup proceeded")
	}
	select {
	case <-joined:
	case <-time.After(time.Second):
		t.Fatal("close did not join cleanup return")
	}
	if _, err := os.Lstat(filepath.Join(workspace, created.Scratch.Leaf)); err != nil {
		t.Fatal("cancelled cleanup changed directory", err)
	}
	if viewMutations(runtime.mutations).staging().Run() != run {
		t.Fatal("cancelled cleanup released fence")
	}
	if repeated, err := viewMutations(runtime.mutations).cleanupSelfTestScratchForRun(context.Background(), run, publication); err == nil || repeated != nil {
		t.Fatal("cancelled cleanup repeated")
	}
}

func TestNativeRunCloseJoinsApprovalBeforeScratchAdmission(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	run, err := viewMutations(runtime.mutations).beginSelfTestRun(context.Background(), id, ws)
	if err != nil {
		t.Fatal(err)
	}
	runtime.ingress.effects.Lock()
	returned := make(chan error, 1)
	go func() {
		_, err := viewMutations(runtime.mutations).createSelfTestScratchForRun(context.Background(), run, id, ws, publication)
		returned <- err
	}()
	deadline := time.After(time.Second)
	for {
		viewMutations(runtime.mutations).fixture().Gate().Lock()
		active := runState(run).Active
		viewMutations(runtime.mutations).fixture().Gate().Unlock()
		if active {
			break
		}
		select {
		case <-deadline:
			runtime.ingress.effects.Unlock()
			<-returned
			t.Fatal("scratch call did not enter its original lifetime")
		case <-time.After(time.Millisecond):
		}
	}
	viewMutations(runtime.mutations).closeSelfTestStageAdmission()
	joined := make(chan struct{})
	go func() { viewMutations(runtime.mutations).waitSelfTestStage(); close(joined) }()
	select {
	case <-joined:
		runtime.ingress.effects.Unlock()
		<-returned
		t.Fatal("close did not join the approval refresh")
	case <-time.After(20 * time.Millisecond):
	}
	runtime.ingress.effects.Unlock()
	if err := <-returned; err == nil {
		t.Fatal("cancelled run reached scratch admission")
	}
	select {
	case <-joined:
	case <-time.After(time.Second):
		t.Fatal("close did not observe the original call's return")
	}
	viewMutations(runtime.mutations).fixture().Gate().Lock()
	record, activeRun := viewMutations(runtime.mutations).fixture().Records()[id], viewMutations(runtime.mutations).staging().Run()
	viewMutations(runtime.mutations).fixture().Gate().Unlock()
	if record != nil || activeRun != nil {
		t.Fatal("cancelled pre-admission run did not release cleanly")
	}
}

func TestNativeStandaloneScratchJoinsApprovalBeforeAdmission(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runtime.ingress.effects.Lock()
	returned := make(chan error, 1)
	go func() {
		_, err := viewMutations(runtime.mutations).createSelfTestScratch(ctx, id, ws, publication)
		returned <- err
	}()
	deadline := time.After(time.Second)
	for {
		viewMutations(runtime.mutations).fixture().Gate().Lock()
		active := viewMutations(runtime.mutations).staging().Preflight() != nil
		viewMutations(runtime.mutations).fixture().Gate().Unlock()
		if active {
			break
		}
		select {
		case <-deadline:
			runtime.ingress.effects.Unlock()
			<-returned
			t.Fatal("standalone call did not reserve preflight")
		case <-time.After(time.Millisecond):
		}
	}
	if run, err := viewMutations(runtime.mutations).beginSelfTestRun(context.Background(), id, ws); err == nil || run != nil {
		runtime.ingress.effects.Unlock()
		<-returned
		t.Fatal("run crossed standalone preflight")
	}
	viewMutations(runtime.mutations).closeSelfTestStageAdmission()
	cancel()
	joined := make(chan struct{})
	go func() { viewMutations(runtime.mutations).waitSelfTestStage(); close(joined) }()
	select {
	case <-joined:
		runtime.ingress.effects.Unlock()
		<-returned
		t.Fatal("close did not join standalone refresh")
	case <-time.After(20 * time.Millisecond):
	}
	runtime.ingress.effects.Unlock()
	if err := <-returned; err == nil {
		t.Fatal("cancelled standalone call reached admission")
	}
	select {
	case <-joined:
	case <-time.After(time.Second):
		t.Fatal("close did not join standalone return")
	}
	viewMutations(runtime.mutations).fixture().Gate().Lock()
	record, pending := viewMutations(runtime.mutations).fixture().Records()[id], viewMutations(runtime.mutations).staging().Preflight()
	viewMutations(runtime.mutations).fixture().Gate().Unlock()
	if record != nil || pending != nil {
		t.Fatal("cancelled standalone preflight left an operation")
	}
}

// The scratch ceiling result is its own: a full ledger refuses a fresh scratch
// creation as authority store unavailable, before the operation ID is claimed
// and before any filesystem effect. One slot freed admits the same creation,
// so the refusal is the ceiling, not the settled records' eligibility.
func TestNativeScratchLedgerCeilingRefusesBeforeClaim(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	fillSettledLedger(t, viewMutations(runtime.mutations), 4096)
	claims := operationClaims(runtime.ingress)
	result, err := viewMutations(runtime.mutations).createSelfTestScratch(context.Background(), id, ws, publication)
	var failure *workspacect.Failure
	if result != nil || !errors.As(err, &failure) || *failure != *workspacect.StoreUnavailable().(*workspacect.Failure) {
		t.Fatal("full ledger did not return the scratch ceiling result", result, err)
	}
	if ledgerSize(viewMutations(runtime.mutations)) != 4096 || operationClaimed(runtime.ingress, id) || operationClaims(runtime.ingress) != claims {
		t.Fatal("ceiling refusal recorded or claimed")
	}
	if _, err := os.Lstat(filepath.Join(workspace, state.ScratchPath(id))); !os.IsNotExist(err) {
		t.Fatal("ceiling refusal reached the filesystem", err)
	}
	dropLedgerRecord(viewMutations(runtime.mutations), "settled-filler-0")
	result, err = viewMutations(runtime.mutations).createSelfTestScratch(context.Background(), id, ws, publication)
	if err != nil || result == nil || result.Phase != string(state.Completed) || result.Publication != "durable" || !operationClaimed(runtime.ingress, id) {
		t.Fatal("creation within the ceiling refused", result, err)
	}
}

// R2. A standalone scratch creation claims its operation ID once, in the
// root's one claim set, with the ledger lock already released. Pinned before
// the creation leaves boot: the move keeps the lock order R before L.
func TestNativeScratchClaimsOutsideTheLedgerGate(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	root := runtime.ingress
	probe := &ledgerProbeGate{root: &root.mu, ledger: viewMutations(runtime.mutations)}
	claims, err := operationsvc.New(operationsvc.Dependencies{Gate: probe, Revoked: root.revoked, Valid: desktop.ValidID, Unavailable: workspacect.StoreUnavailable})
	if err != nil {
		t.Fatal(err)
	}
	root.mu.Lock()
	root.operations = claims
	root.mu.Unlock()
	result, err := viewMutations(runtime.mutations).createSelfTestScratch(context.Background(), id, ws, publication)
	if err != nil || result == nil || result.Phase != string(state.Completed) || result.Publication != "durable" {
		t.Fatal("scratch creation failed", result, err)
	}
	root.mu.Lock()
	free := slices.Clone(probe.free)
	root.mu.Unlock()
	if !slices.Equal(free, []bool{true}) || !operationClaimed(root, id) {
		t.Fatal("scratch creation did not claim exactly once outside the ledger lock", free)
	}
	if again, err := viewMutations(runtime.mutations).createSelfTestScratch(context.Background(), id, ws, publication); err == nil || again != nil {
		t.Fatal("replayed scratch operation admitted", again, err)
	}
}

// A refused claim settles the scratch record it was admitted with. The
// operation ID is claimed through the root while the ledger is empty; the
// creation then returns that claim refusal with exactly one settled failure
// record, its attempt ended, no journal admission and no native effect.
// Observation and a replay leave all of it as it was.
func TestNativeScratchPreclaimedIDSettlesTheClaimRefusal(t *testing.T) {
	launch, runtime := retirementStorageFixture(t, true)
	workspace := filepath.Join(launch.Profile.Root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	publication := nativeSettingsPublication(t, runtime, workspace, 1)
	generation, err := strconv.ParseUint(publication.Generation, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	const id = "00000000-0000-4000-8000-000000000005"
	const ws = "00000000-0000-4000-8000-000000000004"
	root := runtime.ingress
	if ledgerSize(viewMutations(runtime.mutations)) != 0 || operationClaimed(root, id) {
		t.Fatal("the ledger or claim set is not empty for the operation")
	}
	if err := root.claim(id); err != nil {
		t.Fatal("preclaim", err)
	}
	claims := operationClaims(root)
	journal, err := mutationsvc.NewOwnerObserver(viewMutations(runtime.mutations).selection(id, generation), viewMutations(runtime.mutations).dependencies.Repository)
	if err != nil {
		t.Fatal(err)
	}
	settled := func(step string, want error) settingsMutationOperation {
		t.Helper()
		record, found := ledgerRecord(viewMutations(runtime.mutations), id)
		if !found || ledgerSize(viewMutations(runtime.mutations)) != 1 || record.Pending || !record.Settled || record.Failure == nil || want != nil && record.Failure != want || record.Stage == nil || record.Run != nil {
			t.Fatalf("%s: not exactly one settled failure record: %#v", step, record)
		}
		select {
		case <-selftestsvc.AttemptFixtureOf(record.Stage).Done:
		default:
			t.Fatalf("%s: the attempt channel is open", step)
		}
		if operationClaims(root) != claims || !operationClaimed(root, id) {
			t.Fatalf("%s: the claim set changed", step)
		}
		var absent *authority.Failure
		if out, err := journal.Observe(context.Background(), mutationsvc.OwnerObservation{WorkspaceID: ws, RelativePath: state.ScratchPath(id)}); out != nil || !errors.As(err, &absent) || absent.Code != "COMPUTER_MUTATION_OPERATION_NOT_FOUND" {
			t.Fatalf("%s: the journal admitted the operation: %#v %v", step, out, err)
		}
		if _, err := os.Lstat(filepath.Join(workspace, state.ScratchPath(id))); !os.IsNotExist(err) {
			t.Fatalf("%s: native effect: %v", step, err)
		}
		return record
	}
	result, refusal := viewMutations(runtime.mutations).createSelfTestScratch(context.Background(), id, ws, publication)
	var failure *workspacect.Failure
	if result != nil || !errors.As(refusal, &failure) || *failure != *workspacect.StoreUnavailable().(*workspacect.Failure) {
		t.Fatal("the creation did not return the claim refusal", result, refusal)
	}
	first := settled("refused claim", refusal)
	observe := func() error {
		t.Helper()
		out, err := viewMutations(runtime.mutations).observeSelfTestScratch(context.Background(), id, ws, generation)
		if out != nil {
			t.Fatal("observed a result for a refused claim", out)
		}
		return err
	}
	if observed := observe(); observed != refusal {
		t.Fatal("observation is not the claim refusal", observed)
	}
	if again, err := viewMutations(runtime.mutations).createSelfTestScratch(context.Background(), id, ws, publication); err == nil || again != nil {
		t.Fatal("replay admitted", again, err)
	}
	if after := settled("replay", refusal); after != first {
		t.Fatalf("replay changed the record: %#v", after)
	}
	if observed := observe(); observed != refusal {
		t.Fatal("observation changed after replay", observed)
	}
}

// selection is the owner selection of one original operation, for a test that
// reads the journal beside the composed owner.
func (s *SettingsMutationIngress) selection(operation string, generation uint64) mutationsvc.OwnerSelection {
	return mutationsvc.OwnerSelection{OperationID: operation, OwnerID: s.computer.ownerID, ProfileID: s.computer.peer.ProfileId, ComputerID: s.computer.computerID, ComputerGeneration: generation}
}
