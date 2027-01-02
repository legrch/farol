package repo

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ProfileTask is one retained task. Pending is the action of its pending
// operation, empty without one.
type ProfileTask struct {
	Snapshot   Snapshot
	Pending    task.Action
	Unstarted  bool // A parentless create with no recorded thread.
	Release    task.Release
	ReleasedAt uint64
	// Started and Seen are what the retained events of its operations tell, in
	// Unix milliseconds: when the provider first and last reported of it. The
	// absence of a report is shown as zero. Started is also zero once
	// the first report of the create is no longer retained.
	Started uint64
	Seen    uint64
	// Reported is the end Codex reported of the turn the task names now, empty
	// without such a report. An event says it: nobody has to have looked, so the
	// task itself may still be running.
	Reported task.Lifecycle
}
