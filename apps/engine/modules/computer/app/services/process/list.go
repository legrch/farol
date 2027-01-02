package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type ListProcessesResult struct {
	Jobs []process.Job
	More bool
}

// ListProcesses includes live handles and recent results of this engine lifetime.
// Historical reads by ID still use the journal. Never derive control from it.
func (on Slotted) ListProcesses(ctx context.Context) (*ListProcessesResult, error) {
	var jobs []process.Job
	err := on.fullAccess(ctx, func() error {
		jobs = on.c.d.Commands.Jobs(on.slot.ConnectionID())
		return nil
	})
	if err != nil {
		return nil, err
	}
	jobs, more := process.RecentJobs(jobs)
	return &ListProcessesResult{
		Jobs: jobs,
		More: more,
	}, nil
}
