package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/tests/support/files"
)

var errStore = errors.New("store unavailable")

func storeUnavailable() error { return errStore }

// stagedNativeDouble creates one staged scratch; it returns receipt and
// err, after cancel when set.
type stagedNativeDouble struct {
	files.Unasked
	creates, mutates int
	receipt          *store.MutationReceipt
	err              error
	held             []bool
	block            chan struct{} // closed once a blocking creation entered
}

func (n *stagedNativeDouble) Mutate(context.Context, store.MutationRequest) (*store.MutationReceipt, error) {
	n.mutates++
	return &store.MutationReceipt{}, nil
}

func (n *stagedNativeDouble) CreateStagedScratch(ctx context.Context, r store.MutationRequest, _ int, _ port.Root) (*store.MutationReceipt, error) {
	n.creates++
	n.held = append(n.held, r.HoldScratchDirectory)
	if n.block != nil {
		close(n.block)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if n.receipt == nil {
		return nil, n.err
	}
	out := *n.receipt
	return &out, n.err
}

// directoryHold is a scratch directory custody that matches identity.
type directoryHold struct {
	closes   int
	closeErr error
}

func (d *directoryHold) Check(id mutation.DirectoryIdentity) error {
	if id != identity {
		return errors.New("mismatch")
	}
	return nil
}
func (d *directoryHold) Close() error { d.closes++; return d.closeErr }

func scratchRequest(op, workspace string) store.MutationRequest {
	binding := mutation.ScratchBinding{RunID: op, Root: "/work", Leaf: mutation.ScratchPath(op), RootIdentity: mutation.DirectoryIdentity{Device: "7", Inode: "2"}, ExpectedInventory: mutation.EmptyScratchInventory}
	return store.MutationRequest{Workspace: store.MutationDescriptor{WorkspaceID: workspace}, Operation: mutation.Scratch{Binding: binding}}
}

func staged(t *testing.T, h *harness, native StagedNative, hold bool) StagedWorkspace {
	t.Helper()
	out, err := h.v.StageWorkspace(context.Background(), StageWorkspaceCommand{OperationID: original, Native: native, Hold: hold, Unavailable: storeUnavailable})
	if err != nil {
		t.Fatal(err)
	}
	return out.Workspace
}

func unknownOutcome(err error) bool {
	var f *authority.Failure
	return errors.As(err, &f) && f.Code == "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"
}

func TestStageWorkspaceRefusesWithoutItsParts(t *testing.T) {
	h := newHarness(t, context.Background())
	if _, err := h.v.StageWorkspace(context.Background(), StageWorkspaceCommand{OperationID: original, Unavailable: storeUnavailable}); !errors.Is(err, ErrUnavailable) {
		t.Fatal("no native")
	}
	if _, err := h.v.StageWorkspace(context.Background(), StageWorkspaceCommand{OperationID: original, Native: &stagedNativeDouble{}}); !errors.Is(err, ErrUnavailable) {
		t.Fatal("no refusal")
	}
	var zero StagedWorkspace
	if _, err := zero.Mutate(context.Background(), store.MutationRequest{}); !errors.Is(err, ErrUnavailable) || zero.TakeCustody() != nil {
		t.Fatal("zero workspace")
	}
}

func TestStagedWorkspaceStagesOnlyTheOriginalScratch(t *testing.T) {
	h := newHarness(t, context.Background())
	h.admit(t, nil, original)
	native := &stagedNativeDouble{receipt: &store.MutationReceipt{Directory: identity}}
	w := staged(t, h, native, false)
	if _, err := w.Mutate(context.Background(), store.MutationRequest{}); err != nil || native.mutates != 1 {
		t.Fatal("ordinary write left its path", err)
	}
	other := scratchRequest(other, "work")
	for name, request := range map[string]store.MutationRequest{"another run": other, "no workspace": scratchRequest(original, ""), "foreign workspace": scratchRequest(original, "other"), "not a scratch": {Workspace: store.MutationDescriptor{WorkspaceID: "work"}}} {
		if m, err := w.BeginStage(context.Background(), request); m != nil || !errors.Is(err, errStore) {
			t.Fatal(name, err)
		}
	}
	if h.v.s.stagePending || h.l.records[original].attempt.st.attempted {
		t.Fatal("a refused stage consumed the attempt")
	}
	m, err := w.BeginStage(context.Background(), scratchRequest(original, "work"))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := m.Execute(context.Background())
	if err != nil || receipt == nil || native.creates != 1 || native.held[0] {
		t.Fatal("execute", receipt, err)
	}
	if _, err := m.Execute(context.Background()); !errors.Is(err, errStore) || native.creates != 1 {
		t.Fatal("native creation repeated", err)
	}
	m.Release()
	m.Release()
	if h.v.s.stagePending {
		t.Fatal("stage not released")
	}
	if again, err := w.BeginStage(context.Background(), scratchRequest(original, "work")); again != nil || !errors.Is(err, errStore) {
		t.Fatal("original attempt staged again")
	}
}

func TestStagedWorkspaceKeepsOrClosesTheCreatedCustody(t *testing.T) {
	for _, c := range []struct {
		name      string
		hold      bool
		custody   bool
		identity  mutation.DirectoryIdentity
		nativeErr error
		closeErr  error
		unknown   bool
		kept      bool
		closes    int
	}{
		{name: "held", hold: true, custody: true, identity: identity, kept: true},
		{name: "held without custody", hold: true, identity: identity, unknown: true},
		{name: "held with another directory", hold: true, custody: true, identity: mutation.DirectoryIdentity{Device: "9", Inode: "9"}, unknown: true, closes: 1},
		{name: "native failure", custody: true, identity: identity, nativeErr: errors.New("refused"), closes: 1},
		{name: "native failure close lost", custody: true, identity: identity, nativeErr: errors.New("refused"), closeErr: errors.New("close"), unknown: true, closes: 1},
		{name: "unheld", custody: true, identity: identity, kept: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, context.Background())
			h.admit(t, nil, original)
			hold := &directoryHold{closeErr: c.closeErr}
			receipt := &store.MutationReceipt{Directory: c.identity}
			if c.custody {
				receipt.ScratchDirectory = hold
			}
			native := &stagedNativeDouble{receipt: receipt, err: c.nativeErr}
			w := staged(t, h, native, c.hold)
			m, err := w.BeginStage(context.Background(), scratchRequest(original, "work"))
			if err != nil {
				t.Fatal(err)
			}
			out, err := m.Execute(context.Background())
			m.Release()
			if native.held[0] != c.hold || out == nil || out.ScratchDirectory != nil {
				t.Fatal("request or receipt", native.held, out)
			}
			if unknownOutcome(err) != c.unknown || c.nativeErr != nil && !c.unknown && err != c.nativeErr {
				t.Fatal("outcome", err)
			}
			custody := w.TakeCustody()
			if (custody != nil) != c.kept || hold.closes != c.closes || w.TakeCustody() != nil {
				t.Fatal("custody", custody, hold.closes)
			}
		})
	}
}

func TestStagedExecuteForwardsCancellationToItsLease(t *testing.T) {
	h := newHarness(t, context.Background())
	h.admit(t, nil, original)
	native := &stagedNativeDouble{block: make(chan struct{})}
	w := staged(t, h, native, false)
	m, err := w.BeginStage(context.Background(), scratchRequest(original, "work"))
	if err != nil {
		t.Fatal(err)
	}
	if StagedStage(m) == nil || StagedStage(nil) != nil {
		t.Fatal("stage seam")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := m.Execute(ctx); done <- err }()
	<-native.block
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal("cancel not forwarded", err)
	}
	m.Release()
}
