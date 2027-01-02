package command

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// control is one claimed cancellation of the attempt p, or its exited child.
type control struct {
	c         *call
	p         *Attempt
	operation string
	service   capabilityport.Process
	exited    bool
	settled   bool
	requested bool
}

// Control looks once at the ledger and claims the cancellation of the
// operation for slot. The engine keeps its one-shot cancellation ACK.
func (r *Capability) Control(params capabilityport.ControlParams) (capabilityport.CommandControl, error) {
	operation := params.Operation
	handle := params.Handle
	slot := params.Slot

	c, _ := r.read()
	if c.d.Ledger == nil || slot == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	host := slot.Host()
	if !host.Client.Valid() {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	var claim *control
	var err error

	c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		record := held.Attempt(operation)
		entry := held.Entry(operation)
		switch {
		case record == nil || record.Value == nil || record.Value.execution.Origin.Host.Client != host.Client:
			err = refuse("PROCESS_UNAVAILABLE")
		case ledger.StartBlocked(*held.State(), record.Value.Client()) || entry.Missing || entry.Phase == ledger.Pending || !record.Value.hasService():
			err = refuse("PROCESS_UNAVAILABLE")
		// Only Full supports a later slot of the same trusted client.
		case !record.Value.execution.Origin.BelongsTo(slot.ConnectionID()) || !record.Value.full && (record.Value.owner != slot || record.Value.execution.Origin.Host != host):
			err = refuse("PROCESS_CONTROL_LIFETIME_MISMATCH")
		case record.Value.cancelling || record.Value.capturing:
			err = refuse("PROCESS_UNAVAILABLE")
		case record.Value.cancelUnknown || record.Value.execution.Unacknowledged():
			err = uncertain()
		// Acknowledged publication retains the original supervisor and root
		// exit. A later Cancel cannot control that exited supervisor. Refuse
		// before any claim or signal; do not promote its unverified
		// descendant cleanup.
		case record.Value.execution.Result != nil && record.Value.execution.Publication != "":
			switch {
			case record.Value.released == nil && !record.Value.execution.Result.Valid() || !record.Value.execution.Original(operation):
				err = uncertain()
			case record.Value.execution.Result.Observation.Handle != handle:
				err = refuse("PROCESS_HANDLE_MISMATCH")
			default:
				claim = &control{
					p:      record.Value,
					exited: true,
				}
			}
		default:
			claim = c.claim(held, operation, record.Value)
		}
	})
	if err != nil {
		return nil, err
	}
	return claim, nil
}

// claim fences retirement and collection until End releases the child.
func (c *call) claim(held repoport.LedgerHeld[*Attempt], operation string, p *Attempt) *control {
	p.cancelling = true
	p.cancelDone = make(chan struct{})
	settled := held.Entry(operation).Phase == ledger.Settled
	held.Settle(repoport.SettleParams{
		ID:      operation,
		Settled: false,
	})
	return &control{
		c:         c,
		p:         p,
		operation: operation,
		service:   p.service,
		settled:   settled,
	}
}

// Full reports that the attempt runs with full access.
func (x *control) Full() bool { return x.p.full }

// Exited reports that the child's publication was acknowledged: nothing was
// claimed.
func (x *control) Exited() bool { return x.exited }

// Stop asks the claimed child to end.
func (x *control) Stop(ctx context.Context, handle string) (process.CancelStatus, error) {
	status, err := x.service.Stop(ctx, handle)
	x.requested = err == nil && acknowledged(status)
	return status, err
}

func acknowledged(status process.CancelStatus) bool {
	return status == process.CancelStatusRequested || status == process.CancelStatusAlreadyTerminal
}

// End releases the claim. An unknown outcome stays on the attempt.
func (x *control) End(unknown bool) {
	c, p, operation, settled := x.c, x.p, x.operation, x.settled
	c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		p.stopRequested = p.stopRequested || x.requested
		p.cancelling = false
		close(p.cancelDone)
		p.cancelUnknown = p.cancelUnknown || unknown
		if record := held.Attempt(operation); record != nil && record.Value == p {
			held.Settle(repoport.SettleParams{
				ID:      operation,
				Settled: settled && !p.cancelUnknown,
			})
		}
	})
}
