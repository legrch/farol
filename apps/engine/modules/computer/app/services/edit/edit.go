package edit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Execute makes the one attempt of an operation. Once admitted, the operation
// ID is consumed whatever follows: a failure before execution settles the record
// with that refusal, and a failure after execution started is never settled.
func (e *Edits) Execute(ctx context.Context, selected capability.EditSelection, in capability.EditInput) (*mutation.Outcome, error) {
	operation, path := selected.OperationID, in.Operation.RelativePath
	if !e.open(ctx) || e.d.Sizes() == nil || !e.shaped(operation, in) {
		return nil, invalid()
	}
	// Refuse before the renewal can wait on the effects gate a recovery Open
	// holds. The admission decides again.
	early, err := e.d.Ledger.CheckEdit(ctx)
	if err != nil || early != ledger.Admitted {
		return nil, errAttemptConsumed
	}
	if err := e.d.Renew(ctx); err != nil {
		return nil, err
	}
	generation, err := e.bound(in)
	if err != nil {
		return nil, err
	}
	// One ledger critical section rechecks every exclusion, the ceiling
	// included, and inserts the pending record; the claim follows outside it.
	refusal, admission, err := e.d.Ledger.AdmitEdit(ctx, operation, ledger.Edit{Workspace: in.WorkspaceID, Path: path, Generation: generation})
	if err != nil {
		return nil, err
	}
	if refusal != ledger.Admitted {
		return nil, errAttemptConsumed
	}
	refuse := func(err error) (*mutation.Outcome, error) {
		admission.Finish(ctx, ledger.Outcome{Failure: err, Settled: true}, nil)
		return nil, err
	}
	if err := validate(in); err != nil {
		return refuse(err)
	}
	execution, err := e.d.Engine().Open(ctx, operation, generation, in.Authority)
	if err != nil {
		return refuse(err)
	}
	// The effect may have happened from here on: the record keeps its
	// observer, never the edit, and only a durable terminal settles it.
	out, err := execution.Execute(ctx, in.WorkspaceID, in.Operation)
	out, err = disclosed(mutation.Asked{OperationID: operation, WorkspaceID: in.WorkspaceID, RelativePath: path, ComputerGeneration: generation}, out, err)
	admission.Finish(ctx, ledger.Outcome{Failure: err, Settled: out.Settled()}, execution.Observer())
	return out, err
}
