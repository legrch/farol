package process

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// CancelProcessCommand cancels the original attempt OperationID through its handle
// as the new operation CancelOperationID.
type CancelProcessCommand struct {
	CancelOperationID string
	OperationID       string
	Handle            string
}

// CancelProcessResult is the cancellation acknowledgement.
type CancelProcessResult struct {
	Status process.CancelStatus
}

// CancelProcess is cleanup of the SAME live owner, not a fresh execution admission.
// A different connector lifetime may observe, but cannot recover a control
// handle from stored bytes. The engine keeps its one-shot cancellation ACK.
func (on Slotted) CancelProcess(ctx context.Context, cmd CancelProcessCommand) (*CancelProcessResult, error) {
	c, slot, operation, handle := on.c, on.slot, cmd.OperationID, cmd.Handle
	if ctx == nil || ctx.Err() != nil || !c.slot(slot) || !c.valid(cmd.CancelOperationID) || !c.valid(operation) || !c.valid(handle) || cmd.CancelOperationID == operation {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	control, err := c.d.Commands.Control(capabilityport.ControlParams{
		Operation: operation,
		Handle:    handle,
		Slot:      slot,
	})
	if err != nil {
		return nil, err
	}
	if control.Exited() {
		if control.Full() {
			if err := on.fullAccess(ctx, nil); err != nil {
				return nil, err
			}
		}
		if err := current(ctx, slot, refuse("PROCESS_UNAVAILABLE")); err != nil {
			return nil, err
		}
		return nil, refuse("PROCESS_ALREADY_EXITED")
	}
	if err := current(ctx, slot, refuse("PROCESS_UNAVAILABLE")); err != nil {
		control.End(false)
		return nil, err
	}
	if control.Full() {
		if err := on.fullAccess(ctx, nil); err != nil {
			control.End(false)
			return nil, err
		}
	}
	if err := c.d.Claim.Consume(cmd.CancelOperationID); err != nil {
		control.End(false)
		return nil, err
	}
	if control.Full() {
		if err := current(ctx, slot, refuse("PROCESS_UNAVAILABLE")); err != nil {
			control.End(false)
			return nil, err
		}
	}
	// No owner or ledger lock spans a child call. Stop may remain necessary
	// after the original execution lease expires; it never renews or
	// dispatches work.
	out, err := control.Stop(ctx, handle)
	if err != nil {
		if failure, ok := process.Refused(err).(*domain.ProcessFailure); ok && !failure.Unknown {
			control.End(false)
			return nil, failure
		}
	}
	unknown := err != nil || out == process.CancelStatusUnknown || ctx.Err() != nil
	if !unknown {
		// A late withdrawal cannot disclose an ACK as a current success. The
		// attempted cleanup stays consumed; another current read cannot reset
		// it.
		unknown = current(ctx, slot, uncertain()) != nil
	}
	control.End(unknown)
	if unknown {
		return nil, uncertain()
	}
	return &CancelProcessResult{Status: out}, nil
}
