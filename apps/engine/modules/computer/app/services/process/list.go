package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type ListQuery struct{}

type ListResult struct {
	Jobs []processdomain.Job
	More bool
}

// List includes live handles and recent results of this engine lifetime.
// Historical reads by ID still use the journal. Never derive control from it.
func (on Slotted) List(ctx context.Context, _ ListQuery) (*ListResult, error) {
	var jobs []processdomain.Job
	err := on.fullAccess(ctx, func() error {
		on.c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
			for id, p := range held.Attempts() {
				if !p.full || p.handle == "" || !p.execution.Origin.BelongsTo(on.slot.ConnectionID()) || p.execution.Origin.OwnerID != on.c.d.OwnerID || p.execution.Origin.ComputerID != on.c.d.ComputerID || p.execution.Origin.Host.ProfileID != on.c.d.ProfileID || held.Entry(id).Phase == ledger.Pending {
					continue
				}
				state := processdomain.Running
				switch {
				case p.collectionErr != nil || p.cancelUnknown || p.execution.Unacknowledged():
					state = processdomain.Unknown
				case p.execution.Result != nil:
					state = p.execution.Result.Observation.Completed()
				}
				jobs = append(jobs, processdomain.Job{OperationID: id, Handle: p.handle, State: state, StartedAt: p.startedAt})
			}
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	jobs, more := processdomain.RecentJobs(jobs)
	return &ListResult{Jobs: jobs, More: more}, nil
}
