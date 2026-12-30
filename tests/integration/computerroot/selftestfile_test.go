package computerroot_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
)

type fileWorkspaceHold struct {
	closed   int
	closeErr error
}

func (h *fileWorkspaceHold) Check(state.DirectoryIdentity) error {
	if h.closed != 0 {
		return errors.New("closed")
	}
	return nil
}

func (h *fileWorkspaceHold) Close() error { h.closed++; return h.closeErr }

type selfTestFileNative struct {
	*chatMutationNative
	bound   int
	binding state.ScratchCleanupBinding
}

func (n *selfTestFileNative) MutateScratch(ctx context.Context, request computerstore.MutationRequest, binding state.ScratchCleanupBinding) (*computerstore.MutationReceipt, error) {
	n.bound++
	n.binding = binding
	if n.bound == 2 && (request.ScratchExpectedFile == nil || request.ScratchExpectedFile.Inode != "20") {
		return nil, &mutationct.Failure{Code: "COMPUTER_INVALID_REQUEST", Source: "contract", Retry: "never"}
	}
	out, err := n.chatMutationNative.Mutate(ctx, request)
	if err == nil && out != nil {
		inode := "20"
		if n.bound == 2 {
			inode = "21"
		}
		out.ScratchFile = state.DirectoryIdentity{Device: "1", Inode: inode}
		out.ScratchFileHold = &fileWorkspaceHold{}
	}
	return out, err
}

func TestSelfTestFileUsesRetainedCustodyThroughWriteAndEdit(t *testing.T) {
	s, run, journal, native := selfTestFileFixture(t)
	editRun(run, func(f *selftestsvc.RunFixture) { f.ScratchCustody = &fileWorkspaceHold{} })
	editRun(run, func(f *selftestsvc.RunFixture) { f.ScratchIdentity = state.DirectoryIdentity{Device: "1", Inode: "10"} })
	write, err := s.mutations().mutateFixture(context.Background(), run, s, connectorSlotHandle(t, s), "self-write", "write-call", false)
	if err != nil || write == nil || write.Phase != "completed" || write.Publication != "durable" || runState(run).FixtureCustody == nil || runState(run).FixtureOperation != "self-write" {
		t.Fatal("write", write, err)
	}
	old := runState(run).FixtureCustody.(*fileWorkspaceHold)
	edit, err := s.mutations().mutateFixture(context.Background(), run, s, connectorSlotHandle(t, s), "self-edit", "edit-call", true)
	if err != nil || edit == nil || edit.Phase != "completed" || edit.Publication != "durable" || old.closed != 1 || runState(run).FixtureCustody == nil || runState(run).FixtureOperation != "self-edit" || runState(run).FixtureFileIdentity.Inode != "21" || runState(run).FixtureFileHash != selfTestFileHash(selfTestFileAfter) {
		t.Fatal("edit", edit, err)
	}
	observation, err := s.observeMutation(context.Background(), connectorSlotHandle(t, s), "self-edit", mutationsvc.ConnectorObservation{WorkspaceID: "work", RelativePath: state.ScratchPath(run.Operation()) + "/check.txt"})
	if err != nil || observation == nil || observation.Receipt == nil || observation.Receipt.AfterSHA256 != selfTestFileHash(selfTestFileAfter) {
		t.Fatal("observation", observation, err)
	}
	if out, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "ordinary-write", "ordinary-call", connectorWriteFixture()); err == nil || out != nil {
		t.Fatal("run fence bypassed")
	}
	if native.bound != 2 || journal.admits != 2 || journal.saves != 2 {
		t.Fatal("wrong operation count")
	}
	fileHold, dirHold := runState(run).FixtureCustody.(*fileWorkspaceHold), runState(run).ScratchCustody.(*fileWorkspaceHold)
	if err := s.mutations().closeSelfTestCustody(); err != nil || fileHold.closed != 1 || dirHold.closed != 1 {
		t.Fatal("shutdown custody", err)
	}
}

func TestSelfTestFileLostSaveDoesNotTransferCustodyOrRepeat(t *testing.T) {
	s, run, journal, native := selfTestFileFixture(t)
	editRun(run, func(f *selftestsvc.RunFixture) { f.ScratchCustody = &fileWorkspaceHold{} })
	editRun(run, func(f *selftestsvc.RunFixture) { f.ScratchIdentity = state.DirectoryIdentity{Device: "1", Inode: "10"} })
	journal.saveFault = "after"
	out, err := s.mutations().mutateFixture(context.Background(), run, s, connectorSlotHandle(t, s), "self-write", "write-call", false)
	if (err == nil && (out == nil || out.Publication != "memory_only")) || runState(run).FixtureCustody != nil || native.bound != 1 {
		t.Fatal("unconfirmed write", out, err)
	}
	if out, err := s.mutations().mutateFixture(context.Background(), run, s, connectorSlotHandle(t, s), "self-edit", "edit-call", true); err == nil || out != nil || native.bound != 1 {
		t.Fatal("unconfirmed write authorized edit")
	}
}

func TestSelfTestFileCloseUnknownDoesNotCloseOldHandleTwice(t *testing.T) {
	s, run, _, native := selfTestFileFixture(t)
	editRun(run, func(f *selftestsvc.RunFixture) { f.ScratchCustody = &fileWorkspaceHold{} })
	editRun(run, func(f *selftestsvc.RunFixture) { f.ScratchIdentity = state.DirectoryIdentity{Device: "1", Inode: "10"} })
	if out, err := s.mutations().mutateFixture(context.Background(), run, s, connectorSlotHandle(t, s), "self-write", "write-call", false); err != nil || out == nil || out.Phase != "completed" {
		t.Fatal("write", out, err)
	}
	old := runState(run).FixtureCustody.(*fileWorkspaceHold)
	old.closeErr = errors.New("lost close acknowledgement")
	out, err := s.mutations().mutateFixture(context.Background(), run, s, connectorSlotHandle(t, s), "self-edit", "edit-call", true)
	if err != nil || out == nil || out.Phase != "outcome_unknown" || old.closed != 1 || runState(run).FixtureCustody != nil {
		t.Fatal("close uncertainty", out, err)
	}
	if err := s.mutations().closeSelfTestCustody(); err != nil || old.closed != 1 {
		t.Fatal("old close repeated", err, old.closed)
	}
	if out, err := s.mutations().mutateFixture(context.Background(), run, s, connectorSlotHandle(t, s), "edit-again", "another-call", true); err == nil || out != nil || native.bound != 2 {
		t.Fatal("uncertain edit repeated")
	}
}

// Real connector/mutation policy owners with injected journal and filesystem.
// This is not a native filesystem or running ChatGPT acceptance test.
func selfTestFileFixture(t *testing.T) (*computerConnector, *selfTestRunLease, *chatMutationJournal, *selfTestFileNative) {
	t.Helper()
	s, _, journal, rawNative, _ := connectorMutationFixture(t)
	native := &selfTestFileNative{chatMutationNative: rawNative}
	s.mutations().dependencies.Native, s.mutations().dependencies.Scratch = native, native
	withStaging(s.mutations(), true, stageinfra.Fixture{}.Owner(), context.Background())
	const id = "00000000-0000-4000-8000-000000000001"
	run, err := s.mutations().beginSelfTestRun(context.Background(), id, "work")
	if err != nil {
		t.Fatal(err)
	}
	leaf := state.ScratchPath(id)
	identity := state.Identity{Scope: state.ScopeOwnerSettings, OperationID: id, OwnerID: s.root.ownerID, ProfileID: s.root.peer.ProfileId, ComputerID: s.root.computerID}
	b := state.Binding{Identity: identity, WorkspaceID: "work", ComputerGeneration: 3, RelativePath: leaf, RequestDigest: strings.Repeat("a", 64), Scratch: state.ScratchBinding{RunID: id, Root: "/disposable", Leaf: leaf, RootIdentity: state.DirectoryIdentity{Device: "1", Inode: "2"}, ExpectedInventory: state.EmptyScratchInventory}}
	prepared, err := state.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	created, err := prepared.Complete(state.Receipt{Operation: state.ScratchKind, RelativePath: leaf, Directory: state.DirectoryIdentity{Device: "1", Inode: "10"}})
	if err != nil {
		t.Fatal(err)
	}
	journal.records[identity] = created.Clone()
	s.mutations().fixture().Put(id, &settingsMutationOperation{Workspace: "work", Path: leaf, Generation: 3, Settled: true, Run: run.Owner(), Stage: selftestsvc.AttemptFixture{Created: true, Engine: &mutationsvc.OwnerService{}}.Attempt()})
	return s, run, journal, native
}

func TestSelfTestFileRefusesWithoutContinuousCustody(t *testing.T) {
	s, run, journal, native := selfTestFileFixture(t)
	for _, edit := range []bool{false, true} {
		out, err := s.mutations().mutateFixture(context.Background(), run, s, connectorSlotHandle(t, s), "fixture-operation", "fixture-call", edit)
		if err == nil || out != nil || native.calls != 0 || native.bound != 0 || journal.admits != 0 {
			t.Fatal("unqualified file mutation had effects", out, err)
		}
	}
	if !s.mutations().fixture().ScratchPending() || runState(run).CleanupStarted {
		t.Fatal("refusal released or consumed the original run")
	}
}

const selfTestFileBefore = "Farol self-test\n"
const selfTestFileAfter = "Farol self-test verified\n"

func selfTestFileHash(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}
