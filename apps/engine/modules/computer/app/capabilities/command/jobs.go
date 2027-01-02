package command

import (
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Jobs are the live handles and recent results of the full commands this root
// started for connection, in no order.
func (r *Capability) Jobs(connection string) []process.Job {
	c, _ := r.read()
	if c.d.Ledger == nil {
		return nil
	}
	id := c.d.Identity.Identity()
	var jobs []process.Job
	c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		for operation, p := range held.Attempts() {
			if !p.full || p.handle == "" || !p.execution.Origin.BelongsTo(connection) || p.execution.Origin.OwnerID != id.OwnerID || p.execution.Origin.ComputerID != id.ComputerID || p.execution.Origin.Host.ProfileID != id.ProfileID || held.Entry(operation).Phase == ledger.Pending {
				continue
			}
			state := process.Running
			switch {
			case p.collectionErr != nil || p.cancelUnknown || p.execution.Unacknowledged():
				state = process.Unknown
			case p.execution.Result != nil:
				state = p.execution.Result.Observation.Completed()
			}
			jobs = append(jobs, process.Job{
				OperationID: operation,
				Handle:      p.handle,
				State:       state,
				StartedAt:   p.startedAt,
			})
		}
	})
	return jobs
}
