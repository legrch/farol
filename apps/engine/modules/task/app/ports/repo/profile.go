package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ProfileOwner is the one journal owner of a Task ID. Implementations are
// comparable handles of that exact owner.
type ProfileOwner interface {
	Select(task.CurrentBinding) (SelectedJournal, error)
}

// ProfileJournal is the already qualified Task journal of one lifetime.
type ProfileJournal interface {
	Owner(taskID string) (ProfileOwner, error)
	// Unreadable is AdmissionJournal's: no new turn can ever work over it.
	Unreadable() bool
	// Fenced is AdmissionJournal's: the last write may or may not have arrived, so
	// what is not found may still be there.
	Fenced() bool
	// List, Lookup and Read answer for every task of the journal and change
	// nothing. The caller decides which of them it may name to anyone.
	List(context.Context) ([]ProfileTask, error)
	// RejectUnstarted compares the snapshot and verifies empty create lineage
	// in the same write that closes the pending admission.
	RejectUnstarted(context.Context, Snapshot) error
	// Release compares the owner's exact selection and records only its time.
	Release(ctx context.Context, owner string, target task.Release, at uint64) (uint64, error)
	Lookup(ctx context.Context, operationID string) (*Operation, error)
	Read(ctx context.Context, taskID string) (*Snapshot, error)
	Close() error
}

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
	Started, Seen uint64
	// Reported is the end Codex reported of the turn the task names now, empty
	// without such a report. An event says it: nobody has to have looked, so the
	// task itself may still be running.
	Reported task.Lifecycle
}
