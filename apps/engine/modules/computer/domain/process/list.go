package process

import (
	"cmp"
	"slices"
)

// Job is one command of an engine lifetime as a list shows it.
type Job struct {
	OperationID, Handle string
	State               State
	StartedAt           int64
}

// recentJobs is how many jobs one list shows.
const recentJobs = 50

// RecentJobs sorts jobs in place, the running ones first and then the latest
// started, and answers at most 50 of them and whether there were more.
func RecentJobs(jobs []Job) ([]Job, bool) {
	slices.SortFunc(jobs, func(a, b Job) int {
		if (a.State == Running) != (b.State == Running) {
			if a.State == Running {
				return -1
			}
			return 1
		}
		if a.StartedAt != b.StartedAt {
			return cmp.Compare(b.StartedAt, a.StartedAt)
		}
		return cmp.Compare(a.OperationID, b.OperationID)
	})
	return jobs[:min(recentJobs, len(jobs))], len(jobs) > recentJobs
}
