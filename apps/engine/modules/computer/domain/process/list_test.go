package process

import (
	"fmt"
	"testing"
)

func TestRecentJobsShowsTheRunningThenTheLatest(t *testing.T) {
	job := func(operation string, state State, at int64) Job {
		return Job{
			OperationID: operation,
			State:       state,
			StartedAt:   at,
		}
	}
	many := func(count int) []Job {
		var jobs []Job
		for i := range count {
			jobs = append(jobs, job(fmt.Sprintf("%02d", i), Exited, 1))
		}
		return jobs
	}
	for name, tc := range map[string]struct {
		jobs  []Job
		first string
		last  string
		count int
		more  bool
	}{
		"none":           {nil, "", "", 0, false},
		"running-first":  {[]Job{job("new", Exited, 9), job("old", Running, 1)}, "old", "new", 2, false},
		"latest-first":   {[]Job{job("old", Running, 1), job("new", Running, 2)}, "new", "old", 2, false},
		"by-operation":   {[]Job{job("b", Unknown, 1), job("a", Terminal, 1)}, "a", "b", 2, false},
		"at-the-limit":   {many(50), "00", "49", 50, false},
		"over-the-limit": {many(51), "00", "49", 50, true},
	} {
		jobs, more := RecentJobs(tc.jobs)
		if len(jobs) != tc.count || more != tc.more || tc.count > 0 && (jobs[0].OperationID != tc.first || jobs[len(jobs)-1].OperationID != tc.last) {
			t.Error(name, jobs, more)
		}
	}
}
