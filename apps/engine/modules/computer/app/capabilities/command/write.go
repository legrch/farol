package command

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// input is one claimed write to the child of attempt.
type input struct {
	c       *call
	attempt *Attempt
	service capabilityport.Process
}

// Write looks once at the ledger and claims the child's input for the next
// sequence.
func (r *Capability) Write(cmd capabilityport.CommandWrite) (capabilityport.CommandInput, error) {
	c, _ := r.read()
	if c.d.Ledger == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	var attempt *Attempt
	var service capabilityport.Process
	var err error
	c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		p, _ := original(held, cmd.OperationID)
		switch {
		case p == nil || ledger.StartBlocked(*held.State(), p.Client()) || !p.full || p.handle != cmd.Handle || !p.execution.Origin.BelongsTo(cmd.ConnectionID) || p.service == nil || held.Entry(cmd.OperationID).Phase != ledger.Unsettled:
			err = refuse("PROCESS_UNAVAILABLE")
		case p.inputDone != nil || p.inputUnknown || p.cancelUnknown || p.collectionErr != nil || cmd.Sequence < p.sequence:
			err = uncertain()
		case !p.inputOpen || p.sequence != cmd.Sequence || p.cancelling || p.capturing || p.execution.Attempted:
			err = refuse("PROCESS_UNAVAILABLE")
		default:
			attempt, service = p, p.service
			p.inputDone = make(chan struct{})
		}
	})
	if err != nil {
		return nil, err
	}
	return &input{
		c:       c,
		attempt: attempt,
		service: service,
	}, nil
}

// Input is the input of the claimed child.
func (x *input) Input(ctx context.Context, handle string) (clientport.ChildInput, error) {
	return x.service.Input(ctx, handle)
}

// End releases the claim. A sent input consumed its sequence, and one whose
// outcome is not known fences the pipe.
func (x *input) End(params capabilityport.CommandEndParams) {
	sent := params.Sent
	known := params.Known
	closed := params.Closed

	attempt := x.attempt
	x.c.d.Ledger.WithGate(func(repoport.LedgerHeld[*Attempt]) {
		if sent {
			attempt.sequence++
			attempt.inputUnknown = !known
			attempt.inputOpen = known && !closed
		}
		close(attempt.inputDone)
		attempt.inputDone = nil
	})
}
