package computerroot_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
)

type stagedScratchMissingCustody struct{}

func (stagedScratchMissingCustody) Mutate(context.Context, computerstore.MutationRequest) (*computerstore.MutationReceipt, error) {
	return nil, errors.New("unexpected ordinary mutation")
}

func (stagedScratchMissingCustody) CreateStagedScratch(_ context.Context, r computerstore.MutationRequest, _ int, _ port.Root) (*computerstore.MutationReceipt, error) {
	if !r.HoldScratchDirectory {
		return nil, errors.New("custody not requested")
	}
	return &computerstore.MutationReceipt{Operation: "scratch", RelativePath: r.Operation.Path(), Directory: mutation.DirectoryIdentity{Device: "7", Inode: "44"}}, nil
}

func TestStagedScratchMissingCustodyIsUnknownBeforeSave(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	binding := mutation.ScratchBinding{RunID: id, Root: "/work", Leaf: mutation.ScratchPath(id), RootIdentity: mutation.DirectoryIdentity{Device: "7", Inode: "2"}, ExpectedInventory: mutation.EmptyScratchInventory}
	ledger := withStagingLedger(true, stageinfra.Fixture{}.Owner(), context.Background(), map[string]*settingsMutationOperation{id: {Workspace: "work", Path: binding.Leaf, Pending: true, Stage: selftestsvc.AttemptFixture{}.Attempt()}})
	w := stagedWorkspaceFor(t, ledger, id, stagedScratchMissingCustody{}, true)
	selected, err := w.BeginStage(context.Background(), computerstore.MutationRequest{Workspace: computerstore.MutationDescriptor{WorkspaceID: "work"}, Operation: mutation.Scratch{Binding: binding}})
	if err != nil {
		t.Fatal(err)
	}
	attempt := selected
	selftestsvc.SetStageOwner(selftestsvc.StagedStage(attempt), selftestsvc.StageOwnerFunc(func(ctx context.Context, use func(context.Context, int, port.Root) error) error {
		return use(ctx, 1, port.Root{})
	}))
	receipt, err := attempt.Execute(context.Background())
	var f *authority.Failure
	if !errors.As(err, &f) || f.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || receipt == nil || !receipt.Directory.Valid() {
		t.Fatal("unqualified creation promoted", receipt, err)
	}
	attempt.Release()
}

// In-memory ledger and injected native lifetime. This does not exercise the
// filesystem producer, a runtime, a real process or a live profile.
func TestStagedScratchWorkspaceBindsOriginalOperationAndWorkspace(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	binding := mutation.ScratchBinding{RunID: id, Root: "/work", Leaf: mutation.ScratchPath(id), RootIdentity: mutation.DirectoryIdentity{Device: "7", Inode: "2"}, ExpectedInventory: mutation.EmptyScratchInventory}
	ledger := withStagingLedger(true, stageinfra.Fixture{}.Owner(), context.Background(), map[string]*settingsMutationOperation{id: {Workspace: "work", Path: binding.Leaf, Pending: true, Stage: selftestsvc.AttemptFixture{}.Attempt()}})
	w := stagedWorkspaceFor(t, ledger, id, filesystem.NewMutable("/work"), false)
	request := computerstore.MutationRequest{Workspace: computerstore.MutationDescriptor{WorkspaceID: "work"}, Operation: mutation.Scratch{Binding: binding}}
	foreign := request
	foreign.Workspace.WorkspaceID = "other"
	if value, err := w.BeginStage(context.Background(), foreign); value != nil || err == nil {
		t.Fatal("foreign workspace admitted")
	}
	if selftestsvc.AttemptFixtureOf(ledger.fixture().Records()[id].Stage).Attempted {
		t.Fatal("foreign request consumed original attempt")
	}
	selected, err := w.BeginStage(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	attempt := selected
	selftestsvc.SetStageOwner(selftestsvc.StagedStage(attempt), selftestsvc.StageOwnerFunc(func(context.Context, func(context.Context, int, port.Root) error) error {
		return errors.New("native result unconfirmed")
	}))
	if _, err := attempt.Execute(context.Background()); err == nil {
		t.Fatal("unknown native result promoted")
	}
	if _, err := attempt.Execute(context.Background()); err == nil {
		t.Fatal("native attempt repeated")
	}
	attempt.Release()
	attempt.Release()
	if value, err := w.BeginStage(context.Background(), request); value != nil || err == nil {
		t.Fatal("original attempt readmitted")
	}
	ledger.closeSelfTestStageAdmission()
	ledger.waitSelfTestStage()
}

func TestStagedScratchExecuteCancellationReachesOriginalLease(t *testing.T) {
	id := "00000000-0000-4000-8000-000000000001"
	binding := mutation.ScratchBinding{RunID: id, Root: "/work", Leaf: mutation.ScratchPath(id), RootIdentity: mutation.DirectoryIdentity{Device: "7", Inode: "2"}, ExpectedInventory: mutation.EmptyScratchInventory}
	ledger := withStagingLedger(true, stageinfra.Fixture{}.Owner(), context.Background(), map[string]*settingsMutationOperation{id: {Workspace: "work", Path: binding.Leaf, Pending: true, Stage: selftestsvc.AttemptFixture{}.Attempt()}})
	w := stagedWorkspaceFor(t, ledger, id, filesystem.NewMutable("/work"), false)
	selected, err := w.BeginStage(context.Background(), computerstore.MutationRequest{Workspace: computerstore.MutationDescriptor{WorkspaceID: "work"}, Operation: mutation.Scratch{Binding: binding}})
	if err != nil {
		t.Fatal(err)
	}
	attempt := selected
	entered := make(chan struct{})
	selftestsvc.SetStageOwner(selftestsvc.StagedStage(attempt), selftestsvc.StageOwnerFunc(func(ctx context.Context, _ func(context.Context, int, port.Root) error) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := attempt.Execute(ctx); done <- err }()
	<-entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel not forwarded: %v", err)
	}
	attempt.Release()
}

// stagedWorkspaceFor is the self-test service's staged workspace of id's
// admitted scratch attempt over native, as the scratch creation selects it.
func stagedWorkspaceFor(t *testing.T, ledger *SettingsMutationIngress, id string, native selftestsvc.StagedNative, hold bool) selftestsvc.StagedWorkspace {
	t.Helper()
	out, err := ledger.selftest.StageWorkspace(context.Background(), selftestsvc.StageWorkspaceCommand{OperationID: id, Native: native, Hold: hold, Unavailable: workspacect.StoreUnavailable})
	if err != nil {
		t.Fatal(err)
	}
	return out.Workspace
}
