package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// CancelCommand cancels the original attempt OperationID through its handle
// as the new operation CancelOperationID.
type CancelCommand struct {
	CancelOperationID, OperationID, Handle string
}

// CancelResult is the cancellation acknowledgement.
type CancelResult struct{ Response *StopResult }

// Cancel is cleanup of the SAME live owner, not a fresh execution admission.
// A different connector lifetime may observe, but cannot recover a control
// handle from stored bytes. The engine keeps its one-shot cancellation ACK.
func (on Slotted) Cancel(ctx context.Context, cmd CancelCommand) (*CancelResult, error) {
	c, slot, operation, handle := on.c, on.slot, cmd.OperationID, cmd.Handle
	if ctx == nil || ctx.Err() != nil || !c.slot(slot) || !c.valid(cmd.CancelOperationID) || !c.valid(operation) || !c.valid(handle) || cmd.CancelOperationID == operation {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	var p *Attempt
	var err error
	exited, settled := false, false
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		attempt, _ := held.Attempt(operation)
		entry := held.Entry(operation)
		switch {
		case ledger.StartBlocked(*held.State()) || entry.Missing || entry.Phase == ledger.Pending || attempt == nil || !attempt.hasService():
			err = refuse("PROCESS_UNAVAILABLE")
		// Only Full supports a later slot of the same trusted client.
		case !attempt.execution.Origin.BelongsTo(slot.ConnectionID()) || !attempt.full && (attempt.owner != slot || attempt.execution.Origin.Host != slot.Host()):
			err = refuse("PROCESS_CONTROL_LIFETIME_MISMATCH")
		case attempt.cancelling || attempt.capturing:
			err = refuse("PROCESS_UNAVAILABLE")
		case attempt.cancelUnknown || attempt.execution.Unacknowledged():
			err = uncertain()
		// Acknowledged publication retains the original supervisor and root
		// exit. A later Cancel cannot control that exited supervisor. Refuse
		// before any claim or signal; do not promote its unverified
		// descendant cleanup.
		case attempt.execution.Result != nil && attempt.execution.Publication != "":
			switch {
			case attempt.released == nil && !attempt.execution.Result.Valid() || !attempt.execution.Original(operation):
				err = uncertain()
			case attempt.execution.Result.Observation.Handle != handle:
				err = refuse("PROCESS_HANDLE_MISMATCH")
			default:
				p, exited = attempt, true
			}
		default:
			p = attempt
			p.cancelling = true
			p.cancelDone = make(chan struct{})
			settled = entry.Phase == ledger.Settled
			held.Settle(operation, false) // Retirement cannot pass while control is in flight.
		}
	})
	if err != nil {
		return nil, err
	}
	if exited {
		if p.full {
			if err := on.fullAccess(ctx, nil); err != nil {
				return nil, err
			}
		}
		if err := current(ctx, slot, refuse("PROCESS_UNAVAILABLE")); err != nil {
			return nil, err
		}
		return nil, refuse("PROCESS_ALREADY_EXITED")
	}
	finish := func(unknown bool) {
		c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
			p.cancelling = false
			close(p.cancelDone)
			p.cancelUnknown = p.cancelUnknown || unknown
			if attempt, _ := held.Attempt(operation); attempt == p {
				held.Settle(operation, settled && !p.cancelUnknown)
			}
		})
	}
	if err := current(ctx, slot, refuse("PROCESS_UNAVAILABLE")); err != nil {
		finish(false)
		return nil, err
	}
	if p.full {
		if err := on.fullAccess(ctx, nil); err != nil {
			finish(false)
			return nil, err
		}
	}
	if err := c.d.Claim(cmd.CancelOperationID); err != nil {
		finish(false)
		return nil, err
	}
	if p.full {
		if err := current(ctx, slot, refuse("PROCESS_UNAVAILABLE")); err != nil {
			finish(false)
			return nil, err
		}
	}
	// No owner or ledger lock spans a child call. Stop may remain necessary
	// after the original execution lease expires; it never renews or
	// dispatches work.
	out, err := p.service.Stop(ctx, StopCommand{Handle: handle})
	if err != nil {
		if failure, ok := engine(err).(*processdomain.Failure); ok && !failure.Unknown {
			finish(false)
			return nil, failure
		}
	}
	unknown := err != nil || out == nil || out.Status == processdomain.CancelStatusUnknown || ctx.Err() != nil
	if !unknown {
		// A late withdrawal cannot disclose an ACK as a current success. The
		// attempted cleanup stays consumed; another current read cannot reset
		// it.
		unknown = current(ctx, slot, uncertain()) != nil
	}
	finish(unknown)
	if unknown {
		return nil, uncertain()
	}
	return &CancelResult{Response: out}, nil
}

// Stopped is the child's cancel acknowledgement; an absent result has none.
func (r *CancelResult) Stopped() *StopResult {
	if r == nil {
		return nil
	}
	return r.Response
}

// current refuses with stale unless the slot's host guard is still current.
func current(ctx context.Context, slot capability.Slot, stale error) error {
	return slot.Current(ctx, func(current bool) error {
		if !current {
			return stale
		}
		return nil
	})
}
