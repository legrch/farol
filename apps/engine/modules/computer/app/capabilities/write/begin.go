package write

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Begin admits one attempt on the shared operation ledger, and the root's claim
// set claims its ID; any later error keeps that attempt consumed.
func (c *Capability) Begin(ctx context.Context, in capabilityport.WriteAttempt) (capabilityport.StartedWrite, error) {
	view := c.view()
	if view == nil {
		return nil, mutation.InvalidRequest()
	}
	operation := in.OperationID
	attempt := &Attempt{
		client:     in.Client,
		workspace:  in.Workspace,
		path:       in.Path,
		generation: in.Generation,
	}
	decision, err := view.Admit(ctx, repoport.LedgerAdmission[*Attempt]{
		OperationID: operation,
		Attempt:     attempt,
		Decide: func(held repoport.LedgerHeld[*Attempt]) ledger.Refusal {
			_, exists := held.Attempt(operation)
			return ledger.AdmitConnectorMutation(*held.State(), in.Client, exists, held.Len())
		},
	})
	switch {
	case decision != ledger.Admitted:
		return nil, mutation.UnknownOutcome()
	}
	begun := &started{
		ledger:    view,
		operation: operation,
		attempt:   attempt,
	}
	if err != nil {
		begun.Finish(nil, err, true)
		return nil, err
	}
	return begun, nil
}

// started is one admitted attempt on the ledger it was admitted on.
type started struct {
	ledger    repoport.Ledger[*Attempt]
	operation string
	attempt   *Attempt
}

// Finish keeps the engine and the outcome on the attempt.
func (s *started) Finish(engine capabilityport.MutationAttempt, err error, settled bool) {
	repeat := engine != nil && engine.RefusedAsHeld()
	s.ledger.With(func(held repoport.LedgerHeld[*Attempt]) {
		s.attempt.engine, s.attempt.repeat = engine, repeat
		// A repeat ran nothing, so it has nothing of its own to settle.
		held.Finish(repoport.LedgerFinishParams{
			ID: s.operation,
			Outcome: ledger.Outcome{
				Failure: err,
				Settled: settled || repeat,
			},
		})
	})
}
