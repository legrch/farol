package process

import (
	"cmp"
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type ListQuery struct{}

type ListResult struct {
	Jobs []Job
	More bool
}

// List includes live handles and recent results of this engine lifetime.
// Historical reads by ID still use the journal. Never derive control from it.
func (on Slotted) List(ctx context.Context, _ ListQuery) (*ListResult, error) {
	var jobs []Job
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
				jobs = append(jobs, Job{OperationID: id, Handle: p.handle, State: state, StartedAt: p.startedAt})
			}
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(jobs, func(a, b Job) int {
		if (a.State == processdomain.Running) != (b.State == processdomain.Running) {
			if a.State == processdomain.Running {
				return -1
			}
			return 1
		}
		if a.StartedAt != b.StartedAt {
			return cmp.Compare(b.StartedAt, a.StartedAt)
		}
		return cmp.Compare(a.OperationID, b.OperationID)
	})
	const limit = 50
	return &ListResult{Jobs: jobs[:min(limit, len(jobs))], More: len(jobs) > limit}, nil
}

type Job struct {
	OperationID, Handle string
	State               processdomain.State
	StartedAt           int64
}

// fullAccess checks this slot's current authority, independent of the original
// execution. Full covers every folder. No Workspace command uses this shortcut.
func (on Slotted) fullAccess(ctx context.Context, inspect func() error) error {
	lease, err := on.lease(ctx)
	if err != nil {
		return err
	}
	scope, binding := lease.ConnectorScope(), lease.Binding()
	if on.slot.Commands() != authority.FullCommands || binding.OwnerID != scope.OwnerID || !validConnectorReadScope(scope) ||
		lease.Deadline().After(on.c.d.Clock.Now().Add(authority.OrdinaryExecutionLifetime)) {
		return refuse("PROCESS_UNAVAILABLE")
	}
	guard := observationGuard{current: lease, binding: binding, deadline: lease.Deadline(), connector: &scope, clock: on.c.d.Clock}
	return guard.withAuthority(ctx, processdomain.Seal{Full: true, Write: true}, inspect)
}
