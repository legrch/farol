package selftest

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// scratchCreation creates operation's scratch in workspace once, under the
// publication generation (its decimal wire form), for run when it is set.
// native creates it in the stage owner's descriptor; authorize refreshes the
// approval and resolves the settings authority before the admission; invalid
// and unavailable are the boundary's refusals.
type scratchCreation struct {
	run                              *Run
	operation, workspace, generation string
	native                           StagedNative
	authorize                        func(context.Context) (capability.SelfTestEngines, error)
	invalid, unavailable             func() error
}

// createScratch accepts only an existing approved workspace and an
// owner-selected operation ID. It never accepts a path or renews authority.
// The ledger and the original journal own one attempt and its observation.
// One critical section rechecks every exclusion and inserts the pending
// record; the claim follows outside it, and a refused claim is finished
// settled. A run keeps the created directory's custody; anything else closes
// it. The engine's outcome, nil when none is reported, can come beside an
// error.
func (v *Service) createScratch(ctx context.Context, cmd scratchCreation) (*selftest.Scratch, error) {
	if cmd.invalid == nil || cmd.unavailable == nil || cmd.authorize == nil {
		return nil, ErrUnavailable
	}
	leaf := mutation.ScratchPath(cmd.operation)
	if ctx == nil || ctx.Err() != nil || !mutation.ScratchLeaf(leaf) || !mutation.Identifier(cmd.workspace, 120) {
		return nil, cmd.invalid()
	}
	generation, ok := parseGeneration(cmd.generation)
	if !ok {
		return nil, cmd.invalid()
	}
	if cmd.native == nil {
		return nil, cmd.unavailable()
	}
	run, operation := cmd.run, cmd.operation
	call, err := v.beginScratch(ctx, run, operation, cmd.workspace)
	if err != nil {
		return nil, cmd.unavailable()
	}
	defer call.End()
	ctx = call.Context()
	if v.scratchReserved(run) {
		return nil, cmd.unavailable()
	}
	engines, err := cmd.authorize(ctx)
	if err != nil {
		return nil, err
	}
	admitted, err := v.admitScratch(ctx, run, operation, v.newAttempt(cmd.workspace, leaf, generation))
	if !admitted {
		return nil, cmd.unavailable()
	}
	finish := func(engine capability.SelfTestEngine, err error, settled, created bool) {
		var kept any
		if engine != nil {
			kept = engine
		}
		_ = v.finishScratch(operation, scratchEnd{engine: kept, failure: err, settled: settled, created: created})
	}
	if err != nil {
		finish(nil, err, true, false)
		return nil, err
	}
	staged, err := v.StageWorkspace(ctx, StageWorkspaceCommand{OperationID: operation, Native: cmd.native, Hold: run != nil, Unavailable: cmd.unavailable})
	if err != nil {
		finish(nil, cmd.unavailable(), true, false)
		return nil, cmd.unavailable()
	}
	stage := staged.Workspace
	engine, err := engines(ctx, generation, stage)
	if err != nil {
		finish(nil, err, true, false)
		return nil, err
	}
	result, err := engine.Create(ctx, cmd.workspace, stage)
	custody := stage.TakeCustody()
	settled := err == nil && result != nil && result.Publication == "durable" && (result.Phase == "completed" || result.Phase == "failed")
	if run != nil && settled && result.Phase == "completed" {
		if custody == nil || !result.Receipt {
			settled = false
			err = cmd.unavailable()
		} else {
			_ = v.keepScratchCustody(run, custody, result.Directory)
			custody = nil
		}
	}
	if custody != nil {
		if closeErr := custody.Close(); closeErr != nil {
			settled = false
			err = cmd.unavailable()
		}
	}
	finish(engine, err, settled, settled && result.Phase == "completed")
	return result, err
}

// scratchObservation observes operation's scratch in workspace under
// generation. observer reads a record this runtime did not create; invalid
// and unavailable are the boundary's refusals.
type scratchObservation struct {
	operation, workspace string
	generation           uint64
	observer             func(context.Context, string, string) (*selftest.Scratch, error)
	invalid, unavailable func() error
}

// observeScratch reads the original owner identity only. It allocates no
// lease, alters no historical record and dispatches no other effect. Only
// an outcome of this exact scratch is returned.
func (v *Service) observeScratch(ctx context.Context, q scratchObservation) (*selftest.Scratch, error) {
	if q.invalid == nil || q.unavailable == nil || q.observer == nil {
		return nil, ErrUnavailable
	}
	leaf := mutation.ScratchPath(q.operation)
	if ctx == nil || ctx.Err() != nil || !mutation.ScratchLeaf(leaf) || !mutation.Identifier(q.workspace, 120) || q.generation > mutation.MaxSafeInteger {
		return nil, q.invalid()
	}
	read := v.readScratch(q.operation, q.workspace, q.generation)
	if read.read == ScratchCrossed {
		return nil, q.invalid()
	}
	if read.read == ScratchPending {
		return nil, q.unavailable()
	}
	checked := func(out *selftest.Scratch, err error) (*selftest.Scratch, error) {
		if err != nil {
			return nil, err
		}
		if out == nil || !out.Scratch.Valid() || out.Scratch.RunID != q.operation || out.Scratch.Leaf != leaf {
			return nil, q.invalid()
		}
		return out, nil
	}
	if engine, _ := read.engine.(capability.SelfTestEngine); engine != nil {
		return checked(engine.Observe(ctx, q.workspace, leaf))
	}
	if read.read == ScratchEnded {
		if read.failure != nil {
			return nil, read.failure
		}
		return nil, q.unavailable()
	}
	return checked(q.observer(ctx, q.workspace, leaf))
}
