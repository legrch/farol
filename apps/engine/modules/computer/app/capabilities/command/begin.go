package command

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// Begin admits one attempt on the root's shared operation ledger, whose claim
// set claims its ID. A refused claim finishes the admitted record as before the
// start.
func (r *Capability) Begin(ctx context.Context, cmd capabilityport.CommandAttempt) (capabilityport.StartedCommand, error) {
	c, _ := r.read()
	if !c.ready() {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	operation := cmd.OperationID
	attempt := newAttempt(cmd.Owner, cmd.Generation, cmd.Participant, cmd.Excerpt)
	attempt.full = cmd.Full
	if cmd.Full {
		attempt.shown = cmd.Shown
	}
	attempt.endStart = cmd.End
	client := attempt.Client()
	decision, err := c.d.Ledger.Admit(ctx, repoport.LedgerAdmission[*Attempt]{
		OperationID: operation,
		Attempt:     attempt,
		Decide: func(held repoport.LedgerHeld[*Attempt]) ledger.Refusal {
			record := held.Attempt(operation)
			return ledger.AdmitConnectorProcess(*held.State(), client, held.Entries(), record != nil, held.Len(), attempt.participant, attempt.full)
		},
	})
	switch {
	case decision == ledger.AtCapacity:
		return nil, refuse("PROCESS_UNAVAILABLE")
	case decision != ledger.Admitted:
		return nil, uncertain()
	}
	begun := &started{
		c:         c,
		attempt:   attempt,
		operation: operation,
	}
	if err != nil {
		begun.finish(err, true)
		return nil, err
	}
	return begun, nil
}
