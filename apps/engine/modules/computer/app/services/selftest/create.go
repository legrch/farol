package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ScratchOutcome is the ordinary owner engine's answer for one scratch: its
// phase, publication, receipt directory and binding, with the engine's own
// response for the caller.
type ScratchOutcome struct {
	Phase, Publication string
	Receipt            bool
	Directory          mutation.DirectoryIdentity
	Scratch            mutation.ScratchBinding
	Response           any
}

// ScratchEngine is the ordinary owner engine of one scratch creation: its
// one creation and the observation of its own record.
type ScratchEngine struct {
	Create  func(context.Context, string) (*ScratchOutcome, error)
	Observe func(context.Context, string, string) (*ScratchOutcome, error)
}

// ScratchEngines builds the owner engine of a generation over a workspace.
type ScratchEngines func(context.Context, uint64, store.MutableWorkspace) (*ScratchEngine, error)

// CreateScratchCommand creates OperationID's scratch in Workspace once,
// under the publication Generation (its decimal wire form), for Run when it
// is set. Native creates it in the stage owner's descriptor; Authorize
// refreshes the approval and resolves the settings authority before the
// admission; Invalid and Unavailable are the boundary's refusals.
type CreateScratchCommand struct {
	Run                                *Run
	OperationID, Workspace, Generation string
	Native                             StagedNative
	Authorize                          func(context.Context) (ScratchEngines, error)
	Invalid, Unavailable               func() error
}

// CreateScratchResult is the engine's outcome, nil when none is reported.
type CreateScratchResult struct{ Outcome *ScratchOutcome }

// CreateScratch accepts only an existing approved workspace and an
// owner-selected operation ID. It never accepts a path or renews authority.
// The ledger and the original journal own one attempt and its observation.
// One critical section rechecks every exclusion and inserts the pending
// record; the claim follows outside it, and a refused claim is finished
// settled. A run keeps the created directory's custody; anything else closes
// it. The result can carry an outcome beside its error.
func (v *Service) CreateScratch(ctx context.Context, cmd CreateScratchCommand) (*CreateScratchResult, error) {
	if cmd.Invalid == nil || cmd.Unavailable == nil || cmd.Authorize == nil {
		return nil, ErrUnavailable
	}
	leaf := mutation.ScratchPath(cmd.OperationID)
	if ctx == nil || ctx.Err() != nil || !mutation.ScratchLeaf(leaf) || !mutation.Identifier(cmd.Workspace, 120) {
		return nil, cmd.Invalid()
	}
	generation, ok := parseGeneration(cmd.Generation)
	if !ok {
		return nil, cmd.Invalid()
	}
	if cmd.Native == nil {
		return nil, cmd.Unavailable()
	}
	run, operation := cmd.Run, cmd.OperationID
	call, err := v.BeginScratch(ctx, BeginScratchCommand{Run: run, OperationID: operation, Workspace: cmd.Workspace})
	if err != nil {
		return nil, cmd.Unavailable()
	}
	defer call.End()
	ctx = call.Context()
	if reserved, _ := v.ScratchReserved(ctx, ScratchReservedQuery{Run: run}); reserved.Reserved {
		return nil, cmd.Unavailable()
	}
	engines, err := cmd.Authorize(ctx)
	if err != nil {
		return nil, err
	}
	attempt, _ := v.NewAttempt(ctx, NewAttemptCommand{Workspace: cmd.Workspace, Path: leaf, Generation: generation})
	admission, err := v.AdmitScratch(ctx, AdmitScratchCommand{Run: run, OperationID: operation, Attempt: attempt.Attempt})
	if !admission.Admitted {
		return nil, cmd.Unavailable()
	}
	finish := func(engine *ScratchEngine, err error, settled, created bool) {
		var kept any
		if engine != nil {
			kept = engine
		}
		_, _ = v.FinishScratch(ctx, FinishScratchCommand{OperationID: operation, Engine: kept, Failure: err, Settled: settled, Created: created})
	}
	if err != nil {
		finish(nil, err, true, false)
		return nil, err
	}
	staged, err := v.StageWorkspace(ctx, StageWorkspaceCommand{OperationID: operation, Native: cmd.Native, Hold: run != nil, Unavailable: cmd.Unavailable})
	if err != nil {
		finish(nil, cmd.Unavailable(), true, false)
		return nil, cmd.Unavailable()
	}
	stage := staged.Workspace
	engine, err := engines(ctx, generation, stage)
	if err != nil {
		finish(nil, err, true, false)
		return nil, err
	}
	result, err := engine.Create(ctx, cmd.Workspace)
	custody := stage.TakeCustody()
	settled := err == nil && result != nil && result.Publication == "durable" && (result.Phase == "completed" || result.Phase == "failed")
	if run != nil && settled && result.Phase == "completed" {
		if custody == nil || !result.Receipt {
			settled = false
			err = cmd.Unavailable()
		} else {
			_, _ = v.KeepScratchCustody(ctx, KeepScratchCustodyCommand{Run: run, Custody: custody, Identity: result.Directory})
			custody = nil
		}
	}
	if custody != nil {
		if closeErr := custody.Close(); closeErr != nil {
			settled = false
			err = cmd.Unavailable()
		}
	}
	finish(engine, err, settled, settled && result.Phase == "completed")
	return &CreateScratchResult{Outcome: result}, err
}

// ObserveScratchQuery observes OperationID's scratch in Workspace under
// Generation. Observer reads a record this runtime did not create; Invalid
// and Unavailable are the boundary's refusals.
type ObserveScratchQuery struct {
	OperationID, Workspace string
	Generation             uint64
	Observer               func(context.Context, string, string) (*ScratchOutcome, error)
	Invalid, Unavailable   func() error
}

// ObserveScratchResult is the observed outcome of the original creation.
type ObserveScratchResult struct{ Outcome *ScratchOutcome }

// ObserveScratch reads the original owner identity only. It allocates no
// lease, alters no historical record and dispatches no other effect. Only
// an outcome of this exact scratch is returned.
func (v *Service) ObserveScratch(ctx context.Context, q ObserveScratchQuery) (*ObserveScratchResult, error) {
	if q.Invalid == nil || q.Unavailable == nil || q.Observer == nil {
		return nil, ErrUnavailable
	}
	leaf := mutation.ScratchPath(q.OperationID)
	if ctx == nil || ctx.Err() != nil || !mutation.ScratchLeaf(leaf) || !mutation.Identifier(q.Workspace, 120) || q.Generation > mutation.MaxSafeInteger {
		return nil, q.Invalid()
	}
	read, _ := v.ReadScratch(ctx, ReadScratchQuery{OperationID: q.OperationID, Workspace: q.Workspace, Generation: q.Generation})
	if read.Read == ScratchCrossed {
		return nil, q.Invalid()
	}
	if read.Read == ScratchPending {
		return nil, q.Unavailable()
	}
	checked := func(out *ScratchOutcome, err error) (*ObserveScratchResult, error) {
		if err != nil {
			return nil, err
		}
		if out == nil || !out.Scratch.Valid() || out.Scratch.RunID != q.OperationID || out.Scratch.Leaf != leaf {
			return nil, q.Invalid()
		}
		return &ObserveScratchResult{Outcome: out}, nil
	}
	if engine, _ := read.Engine.(*ScratchEngine); engine != nil {
		return checked(engine.Observe(ctx, q.Workspace, leaf))
	}
	if read.Read == ScratchEnded {
		if read.Failure != nil {
			return nil, read.Failure
		}
		return nil, q.Unavailable()
	}
	return checked(q.Observer(ctx, q.Workspace, leaf))
}
