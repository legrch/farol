package selftest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

var fileOwner = Owner{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}

// creationRecord is the completed original scratch creation of the
// harness's run under generation 1, at the harness's directory identity.
func creationRecord(t *testing.T) *mutation.State {
	t.Helper()
	leaf := mutation.ScratchPath(original)
	b := mutation.Binding{Identity: fileOwner.identity(mutation.ScopeOwnerSettings, original), WorkspaceID: "work", ComputerGeneration: 1, RelativePath: leaf, RequestDigest: strings.Repeat("a", 64),
		Scratch: mutation.ScratchBinding{RunID: original, Root: "/disposable", Leaf: leaf, RootIdentity: mutation.DirectoryIdentity{Device: "1", Inode: "1"}, ExpectedInventory: mutation.EmptyScratchInventory}}
	prepared, err := mutation.NewPrepared(b)
	if err != nil {
		t.Fatal(err)
	}
	created, err := prepared.Complete(mutation.Receipt{Operation: mutation.ScratchKind, RelativePath: leaf, Directory: identity})
	if err != nil {
		t.Fatal(err)
	}
	return created
}

// fileConnector is the connector mutation double: it drives the bound
// workspace once, as the engine does, then answers its outcome.
type fileConnector struct {
	calls    int
	requests []selftest.FileInput
	runs     []capability.SelfTestRun
	owned    []bool
	outcome  func(selftest.FileInput) *selftest.Outcome
	err      error
}

func (c *fileConnector) mutate(ctx context.Context, operation, _ string, request selftest.FileInput, run capability.SelfTestRun) (*selftest.Outcome, error) {
	c.calls++
	c.requests = append(c.requests, request)
	c.runs, c.owned = append(c.runs, run), append(c.owned, run.Owns())
	if _, err := run.Native.Mutate(ctx, store.MutationRequest{}); err != nil {
		return nil, err
	}
	out := c.outcome(request)
	if out != nil {
		out.OperationID = operation
	}
	return out, c.err
}

// durableFile is the confirmed durable outcome of request.
func durableFile(request selftest.FileInput) *selftest.Outcome {
	kind, hash := "write", FileHash(FileBefore)
	if request.Edit {
		kind, hash = "edit", FileHash(FileAfter)
	}
	return &selftest.Outcome{Phase: "completed", Publication: "durable", RelativePath: request.RelativePath, Receipt: true, ReceiptKind: kind, AfterSHA256: hash}
}

// fileNative publishes each mutation's file with a new held custody.
type fileNative struct {
	calls int
	holds []*boundHold
}

func (n *fileNative) MutateScratch(_ context.Context, r store.MutationRequest, _ mutation.ScratchCleanupBinding) (*store.MutationReceipt, error) {
	n.calls++
	hold := &boundHold{}
	n.holds = append(n.holds, hold)
	return &store.MutationReceipt{ScratchFile: mutation.DirectoryIdentity{Device: "1", Inode: string(rune('0' + n.calls))}, ScratchFileHold: hold}, nil
}

func fileCommand(t *testing.T, run *Run, operation string, edit bool, native store.ScratchBoundMutableWorkspace, c *fileConnector) fileMutation {
	record := creationRecord(t)
	return fileMutation{run: run, operation: operation, call: operation + "-call", edit: edit, owner: fileOwner, valid: func(id string) bool { return id != "" && id != "bad" }, native: native,
		load: func(_ context.Context, id mutation.Identity) (*mutation.State, error) {
			if id != fileOwner.identity(mutation.ScopeOwnerSettings, original) {
				return nil, errors.New("unexpected identity")
			}
			return record, nil
		},
		mutate: c.mutate, invalid: invalid, unavailable: storeUnavailable}
}

func TestMutateFileRefusesBeforeAnyEffect(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(*harness, *fileMutation)
		want error
	}{
		"no run":        {func(_ *harness, c *fileMutation) { c.run = nil }, errInvalid},
		"operation":     {func(_ *harness, c *fileMutation) { c.operation = "bad" }, errInvalid},
		"call":          {func(_ *harness, c *fileMutation) { c.call = "bad" }, errInvalid},
		"the run's own": {func(_ *harness, c *fileMutation) { c.operation = original }, errInvalid},
		"no native":     {func(_ *harness, c *fileMutation) { c.native = nil }, errStore},
		"edit first":    {func(_ *harness, c *fileMutation) { c.edit = true }, errStore},
		"no record":     {func(_ *harness, c *fileMutation) { c.load = (&fileConnector{}).noRecord }, errStore},
		"another owner": {func(_ *harness, c *fileMutation) {
			c.owner.ProfileID = "other"
			c.load = func(context.Context, mutation.Identity) (*mutation.State, error) { return creationRecord(t), nil }
		}, errStore},
		"no ports":   {func(_ *harness, c *fileMutation) { c.mutate = nil }, ErrUnavailable},
		"stage held": {func(h *harness, _ *fileMutation) { h.v.s.stagePending = true }, errStore},
		"another dir": {func(h *harness, c *fileMutation) {
			EditRun(c.run, func(f *RunFixture) { f.ScratchIdentity = mutation.DirectoryIdentity{Device: "9", Inode: "9"} })
		}, errStore},
	} {
		h := newHarness(t, context.Background())
		run := h.created(t, &boundHold{})
		native, connector := &fileNative{}, &fileConnector{outcome: durableFile}
		cmd := fileCommand(t, run, "write-op", false, native, connector)
		c.edit(h, &cmd)
		if out, err := h.v.mutateFile(context.Background(), cmd); out != nil || !errors.Is(err, c.want) {
			t.Fatal(name, out, err)
		}
		if connector.calls != 0 || native.calls != 0 || RunFixtureOf(run).FixtureCustody != nil {
			t.Fatal("a refused file mutation reached an effect", name)
		}
	}
}

func (*fileConnector) noRecord(context.Context, mutation.Identity) (*mutation.State, error) {
	return nil, errors.New("missing")
}

func TestMutateFileKeepsOnlyAConfirmedFileAndEditsItOnce(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.created(t, &boundHold{})
	native, connector := &fileNative{}, &fileConnector{outcome: durableFile}
	out, err := h.v.mutateFile(context.Background(), fileCommand(t, run, "write-op", false, native, connector))
	if err != nil || out == nil || out.OperationID != "write-op" {
		t.Fatal("write", out, err)
	}
	write := connector.requests[0]
	if write.Edit || write.Content != FileBefore || write.WorkspaceID != "work" || write.RelativePath != mutation.ScratchPath(original)+"/check.txt" {
		t.Fatal("write request", write)
	}
	got := RunFixtureOf(run)
	if got.FixtureCustody != native.holds[0] || got.FixtureOperation != "write-op" || got.FixtureFileHash != FileHash(FileBefore) || native.holds[0].closed != 0 {
		t.Fatal("written file not kept", got)
	}
	out, err = h.v.mutateFile(context.Background(), fileCommand(t, run, "edit-op", true, native, connector))
	if err != nil || out == nil || out.OperationID != "edit-op" {
		t.Fatal("edit", out, err)
	}
	edit := connector.requests[1]
	if !edit.Edit || edit.ExpectedSHA256 != FileHash(FileBefore) || edit.OldText != FileBefore || edit.NewText != FileAfter || edit.Content != "" {
		t.Fatal("edit request", edit)
	}
	got = RunFixtureOf(run)
	if native.holds[0].closed != 1 || got.FixtureCustody != native.holds[1] || got.FixtureOperation != "edit-op" || got.FixtureFileHash != FileHash(FileAfter) {
		t.Fatal("edited file not kept", got)
	}
	for _, edit := range []bool{false, true} {
		if again, err := h.v.mutateFile(context.Background(), fileCommand(t, run, "again", edit, native, connector)); again != nil || !errors.Is(err, errStore) || connector.calls != 2 {
			t.Fatal("a fixture mutation repeated", edit, err)
		}
	}
}

// The connector mutation admits each fixture mutation as the run's own
// scratch check, owning admission inside the call.
func TestMutateFileHandsTheConnectorTheRunsOwnCheck(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.created(t, &boundHold{})
	native, connector := &fileNative{}, &fileConnector{outcome: durableFile}
	for _, c := range []struct {
		operation string
		edit      bool
	}{{"write-op", false}, {"edit-op", true}} {
		if _, err := h.v.mutateFile(context.Background(), fileCommand(t, run, c.operation, c.edit, native, connector)); err != nil {
			t.Fatal(c.operation, err)
		}
	}
	for i, got := range connector.runs {
		if _, bound := got.Native.(*workspaceHandle); got.Workspace != "work" || got.OperationID != original || got.Owner != run.Owner() || got.Generation != 1 || !got.Bound || !bound || !connector.owned[i] {
			t.Fatal("run", i, got, connector.owned[i])
		}
		if got.Owns() {
			t.Fatal("the run still owns admission after its call", i)
		}
	}
}

// A workspace or request that is not the run's own scratch check is never
// bound: an unbound workspace, another scratch, another workspace or
// another request each leave Bound false.
func TestFileRunIsBoundOnlyToTheRunsOwnScratchCheck(t *testing.T) {
	h := newHarness(t, context.Background())
	run := h.created(t, &boundHold{})
	prepared, err := mutation.NewScratchCleanup(creationRecord(t))
	if err != nil {
		t.Fatal(err)
	}
	write := selftest.FileInput{Content: FileBefore}
	bound := func(native store.ScratchBoundMutableWorkspace, binding mutation.ScratchCleanupBinding) *workspaceHandle {
		return &workspaceHandle{w: &boundWorkspace{native: native, binding: binding}}
	}
	if got := h.v.fileRun(run, bound(&fileNative{}, prepared.Binding()), write); !got.Bound || got.Generation != 1 {
		t.Fatal("the run's own check unbound", got)
	}
	other := prepared.Binding()
	other.Creation.WorkspaceID = "other"
	crossed := prepared.Binding()
	crossed.Creation.Identity.OperationID = "other"
	for name, got := range map[string]capability.SelfTestRun{
		"no native":       h.v.fileRun(run, bound(nil, prepared.Binding()), write),
		"no binding":      h.v.fileRun(run, bound(&fileNative{}, mutation.ScratchCleanupBinding{}), write),
		"other workspace": h.v.fileRun(run, bound(&fileNative{}, other), write),
		"other scratch":   h.v.fileRun(run, bound(&fileNative{}, crossed), write),
		"other request":   h.v.fileRun(run, bound(&fileNative{}, prepared.Binding()), selftest.FileInput{Content: FileAfter}),
	} {
		if got.Bound {
			t.Fatal(name, "bound")
		}
	}
}

func TestFileRequestValidAdmitsOnlyTheTwoFixtureOperations(t *testing.T) {
	write := selftest.FileInput{Content: FileBefore}
	edit := selftest.FileInput{Edit: true, ExpectedSHA256: FileHash(FileBefore), OldText: FileBefore, NewText: FileAfter}
	if !fileRequestValid(write) || !fileRequestValid(edit) {
		t.Fatal("a fixture operation refused")
	}
	for name, request := range map[string]selftest.FileInput{
		"other content": {Content: FileAfter},
		"other digest":  {Edit: true, ExpectedSHA256: FileHash(FileAfter), OldText: FileBefore, NewText: FileAfter},
		"other old":     {Edit: true, ExpectedSHA256: FileHash(FileBefore), OldText: FileAfter, NewText: FileAfter},
		"other new":     {Edit: true, ExpectedSHA256: FileHash(FileBefore), OldText: FileBefore, NewText: FileBefore},
	} {
		if fileRequestValid(request) {
			t.Fatal(name)
		}
	}
}

func TestMutateFileClosesAnUnconfirmedFile(t *testing.T) {
	lost := errors.New("lost")
	for name, c := range map[string]struct {
		outcome func(selftest.FileInput) *selftest.Outcome
		err     error
		want    error
		reply   bool
	}{
		"another digest": {func(r selftest.FileInput) *selftest.Outcome {
			out := durableFile(r)
			out.AfterSHA256 = FileHash("other")
			return out
		}, nil, errStore, false},
		"another path": {func(r selftest.FileInput) *selftest.Outcome {
			out := durableFile(r)
			out.RelativePath = "other"
			return out
		}, nil, errStore, false},
		"not durable": {func(r selftest.FileInput) *selftest.Outcome {
			out := durableFile(r)
			out.Publication = "pending"
			return out
		}, nil, errStore, false},
		"failed": {func(r selftest.FileInput) *selftest.Outcome {
			return &selftest.Outcome{Phase: "failed", Publication: "durable"}
		}, nil, nil, true},
		"lost": {durableFile, lost, lost, true},
	} {
		h := newHarness(t, context.Background())
		run := h.created(t, &boundHold{})
		native, connector := &fileNative{}, &fileConnector{outcome: c.outcome, err: c.err}
		out, err := h.v.mutateFile(context.Background(), fileCommand(t, run, "write-op", false, native, connector))
		if !errors.Is(err, c.want) || (out != nil) != c.reply {
			t.Fatal(name, out, err)
		}
		if native.holds[0].closed != 1 || RunFixtureOf(run).FixtureCustody != nil {
			t.Fatal("an unconfirmed file was kept", name)
		}
	}
}
