package command

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// StopOwned uses the original child even if its connector has closed. It reports
// that the command ended only from a terminal result that was validated. An end
// that is still being read is waited for, and no signal is sent meanwhile.
func (r *Capability) StopOwned(ctx context.Context, operation string) (bool, error) {
	c, err := r.read()
	if err != nil {
		return false, uncertain()
	}
	if c.d.Ledger == nil {
		return false, refuse("PROCESS_UNAVAILABLE")
	}
	id := c.d.Identity()
	var ending *Attempt
	for {
		var wait <-chan struct{}
		var claim *control
		var ended bool
		c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
			if ending != nil {
				// A finished attempt may have left the ledger by now.
				if ended = ending.execution.Result != nil && ending.collectionErr == nil; !ended {
					err = uncertain()
				}
				return
			}
			p, _ := held.Attempt(operation)
			switch {
			case !p.belongs(id, held.Entry(operation)) || ledger.StartBlocked(*held.State(), p.execution.Origin.Host.Client) || p.cleaned():
				err = refuse("PROCESS_UNAVAILABLE")
			case p.cancelling:
				wait = p.cancelDone
			case p.cancelUnknown || p.collectionErr != nil:
				err = uncertain()
			case p.execution.Result != nil:
				ended = true
			case p.capturing:
				ending, wait = p, p.collectionDone
			case p.stopRequested:
				return
			case ctx.Err() != nil:
				err = uncertain()
			default:
				claim = c.claim(held, operation, p)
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
