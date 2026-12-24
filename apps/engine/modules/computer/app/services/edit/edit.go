package edit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// EditCommand is one decoded edit and its target.
type EditCommand struct {
	OperationID, Workspace, Path string
	Request                      capability.SettingsRequest
}

// EditResult is the owner's disclosed response.
type EditResult struct{ Response any }

// Edit makes the one attempt of an operation. Once admitted, the operation ID
// is consumed whatever follows: a failure before execution settles the record
// with that refusal, and a failure after execution started is never settled.
func (s *Service) Edit(ctx context.Context, cmd EditCommand) (*EditResult, error) {
	// Refuse before the renewal can wait on the effects gate a recovery Open
	// holds. The admission decides again.
	early, err := s.d.Ledger.CheckEdit(ctx)
	if err != nil || early != ledger.Admitted {
		return nil, consumed()
	}
	if err := s.d.Renew(ctx); err != nil {
		return nil, err
	}
	generation, err := cmd.Request.Bound()
	if err != nil {
		return nil, err
	}
	// One ledger critical section rechecks every exclusion, the ceiling
	// included, and inserts the pending record; the claim follows outside it.
	refusal, admission, err := s.d.Ledger.AdmitEdit(ctx, cmd.OperationID, ledger.Edit{Workspace: cmd.Workspace, Path: cmd.Path, Generation: generation})
	if err != nil {
		return nil, err
	}
	if refusal != ledger.Admitted {
		return nil, consumed()
	}
	refuse := func(err error) (*EditResult, error) {
		admission.Finish(ctx, ledger.Outcome{Failure: err, Settled: true}, nil)
		return nil, err
	}
	if err := cmd.Request.Validate(); err != nil {
		return refuse(err)
	}
	execution, err := cmd.Request.Open(ctx, generation)
	if err != nil {
		return refuse(err)
	}
	// The effect may have happened from here on: the record keeps its
	// observer, never the edit, and only a durable terminal settles it.
	answer, err := execution.Execute(ctx)
	admission.Finish(ctx, ledger.Outcome{Failure: err, Settled: settled(answer, err)}, execution.Observer())
	if err != nil {
		return nil, err
	}
	return &EditResult{Response: answer.Response}, nil
}
