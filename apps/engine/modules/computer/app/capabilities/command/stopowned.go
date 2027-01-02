package command

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// StopOwned uses the original child even if its connector has closed. It reports
// that the command ended only from a terminal result that was validated. An end
// that is still being read is waited for, and no signal is sent meanwhile.
func (r *Capability) StopOwned(ctx context.Context, params capabilityport.StopOwnedParams) (bool, error) {
	client, operation := params.Client, params.OperationID
	c, err := r.read()
	if err != nil {
		return false, uncertain()
	}
	if c.d.Ledger == nil {
		return false, refuse("PROCESS_UNAVAILABLE")
	}
	id := c.d.Identity.Identity()
	var ending *Attempt
	for {
		var wait <-chan struct{}
		var claim *control
		var ended bool
		c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
			if ending != nil {
				// A finished attempt may have left the ledger by now.
				if ended = ending.execution.Result != nil && ending.collectionErr == nil; !ended {
					err = uncertain()
				}
				return
			}
			record := held.Attempt(operation)
			switch {
			case record == nil || !record.Value.belongs(client, id, held.Entry(operation)) || ownerBlocked(*held.State(), client) || record.Value.cleaned():
				err = refuse("PROCESS_UNAVAILABLE")
			case record.Value.cancelling:
				wait = record.Value.cancelDone
			case record.Value.cancelUnknown || record.Value.collectionErr != nil:
				err = uncertain()
			case record.Value.execution.Result != nil:
				ended = true
			case record.Value.capturing:
				ending, wait = record.Value, record.Value.collectionDone
			case record.Value.stopRequested:
				return
			case ctx.Err() != nil:
				err = uncertain()
			default:
				claim = c.claim(held, operation, record.Value)
			}
		})
		if wait != nil {
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return false, uncertain()
			}
		}
		if claim == nil {
			return ended, err
		}
		status, err := claim.Stop(ctx, claim.service.Handle())
		if err != nil {
			if failure, ok := process.Refused(err).(*domain.ProcessFailure); ok && !failure.Unknown {
				claim.End(false)
				return false, failure
			}
		}
		unknown := err != nil || !acknowledged(status) || ctx.Err() != nil
		claim.End(unknown)
		if unknown {
			return false, uncertain()
		}
		// An already terminal answer is no proof yet: the collector reads the end.
		return false, nil
	}
}
