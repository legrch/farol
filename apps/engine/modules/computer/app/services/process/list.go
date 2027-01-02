package process

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type ListQuery struct{}

type ListResult struct {
	Jobs []process.Job
	More bool
}

// List includes live handles and recent results of this engine lifetime.
// Historical reads by ID still use the journal. Never derive control from it.
func (on Slotted) List(ctx context.Context, _ ListQuery) (*ListResult, error) {
	var jobs []process.Job
	err := on.fullAccess(ctx, func() error {
		jobs = on.c.d.Commands.Jobs(on.slot.ConnectionID())
		return nil
	})
	if err != nil {
		return nil, err
	}
	jobs, more := process.RecentJobs(jobs)
	return &ListResult{
		Jobs: jobs,
		More: more,
	}, nil
}
