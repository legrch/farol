package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// StagedNative is the native workspace that creates one scratch directory
// in a stage owner's retained descriptor; ordinary writes keep its own
// path.
type StagedNative interface {
	store.MutableWorkspace
	CreateStagedScratch(context.Context, store.MutationRequest, int, port.Root) (*store.MutationReceipt, error)
}

// StageWorkspaceCommand selects the staged workspace of OperationID's
// already admitted scratch attempt over Native. Hold keeps the created
// directory's custody for the run; Unavailable is the workspace store's
// refusal.
type StageWorkspaceCommand struct {
	OperationID string
	Native      StagedNative
	Hold        bool
	Unavailable func() error
}

// StageWorkspaceResult is the staged workspace.
type StageWorkspaceResult struct{ Workspace StagedWorkspace }

// StageWorkspace returns the private composition of one already selected
// scratch creation. It performs no effect.
func (v *Service) StageWorkspace(_ context.Context, cmd StageWorkspaceCommand) (*StageWorkspaceResult, error) {
	if cmd.Native == nil || cmd.Unavailable == nil {
		return nil, ErrUnavailable
	}
	return &StageWorkspaceResult{Workspace: StagedWorkspace{w: &stagedWorkspace{v: v, operation: cmd.OperationID, native: cmd.Native, hold: cmd.Hold, unavailable: cmd.Unavailable}}}, nil
}

// StagedWorkspace stages the original scratch creation of one admitted
// attempt in the stage owner's descriptor. Every copy is the same
// workspace.
type StagedWorkspace struct{ w *stagedWorkspace }

var _ store.MutableWorkspace = StagedWorkspace{}
var _ store.StagedMutableWorkspace = StagedWorkspace{}

type stagedWorkspace struct {
	v           *Service
	operation   string
	native      StagedNative
	hold        bool
	unavailable func() error
	custody     store.ScratchDirectoryCustody
}

// Mutate is an ordinary write on the native workspace's own path.
func (w StagedWorkspace) Mutate(ctx context.Context, request store.MutationRequest) (*store.MutationReceipt, error) {
	if w.w == nil || w.w.native == nil {
		return nil, w.refusal()
	}
	return w.w.native.Mutate(ctx, request)
}

func (w StagedWorkspace) refusal() error {
	if w.w == nil || w.w.unavailable == nil {
		return ErrUnavailable
	}
	return w.w.unavailable()
}

// BeginStage reserves the stage for the original attempt's own scratch in
// its own workspace. It authorizes and executes nothing.
func (w StagedWorkspace) BeginStage(ctx context.Context, request store.MutationRequest) (store.StagedMutation, error) {
	s := w.w
	if s == nil || s.v == nil || s.native == nil || ctx == nil || ctx.Err() != nil {
		return nil, w.refusal()
	}
	scratch, ok := request.Operation.(mutation.Scratch)
	if !ok || !scratch.Binding.Valid() || scratch.Binding.RunID != s.operation {
		return nil, w.refusal()
	}
	if request.Workspace.WorkspaceID == "" {
		return nil, w.refusal()
	}
	out, err := s.v.BeginStage(ctx, BeginStageCommand{OperationID: s.operation, Workspace: request.Workspace.WorkspaceID})
	if err != nil {
		return nil, w.refusal()
	}
	request.HoldScratchDirectory = s.hold
	return &stagedAttempt{lease: out.Stage, request: request, parent: w}, nil
}

// TakeCustody returns the created directory's custody, nil for none, and
// leaves the workspace without it: the caller keeps or closes it once.
func (w StagedWorkspace) TakeCustody() store.ScratchDirectoryCustody {
	if w.w == nil {
		return nil
	}
	custody := w.w.custody
	w.w.custody = nil
	return custody
}

// stagedAttempt executes one staged creation through its stage lease.
type stagedAttempt struct {
	lease   *Stage
	request store.MutationRequest
	parent  StagedWorkspace
}

// Execute lends the lease's descriptor to the native creation once and
// keeps the created directory's custody. Cancellation reaches the lease. A
// held creation without its custody, or a failed one whose custody does not
// close, is an unknown outcome.
func (a *stagedAttempt) Execute(ctx context.Context) (*store.MutationReceipt, error) {
	if a == nil || a.lease == nil || a.parent.w == nil || a.parent.w.native == nil || ctx == nil || ctx.Err() != nil {
		return nil, a.parent.refusal()
	}
	p := a.parent.w
	stop := p.v.after(ctx, a.lease.Cancel)
	defer stop()
	var receipt *store.MutationReceipt
	err := a.lease.Run(func(ctx context.Context, fd int, root port.Root) error {
		var err error
		receipt, err = p.native.CreateStagedScratch(ctx, a.request, fd, root)
		return err
	})
	if err == ErrUnavailable {
		err = a.parent.refusal()
	}
	if receipt != nil && receipt.ScratchDirectory != nil {
		p.custody = receipt.ScratchDirectory
		receipt.ScratchDirectory = nil
	}
	if p.hold && err == nil && (receipt == nil || p.custody == nil || p.custody.Check(receipt.Directory) != nil) {
		err = authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace")
	}
	if err != nil && p.custody != nil {
		if closeErr := p.custody.Close(); closeErr != nil {
			err = authority.Fail("WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "native-workspace")
		}
		p.custody = nil
	}
	return receipt, err
}

// Release releases the stage lease.
func (a *stagedAttempt) Release() {
	if a != nil {
		a.lease.Release()
	}
}
