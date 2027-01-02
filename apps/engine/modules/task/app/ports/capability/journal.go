package capability

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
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
	// List, FindOperation and FindTask answer for every task of the journal and change
	// nothing. The caller decides which of them it may name to anyone.
	List(context.Context) ([]repoport.ProfileTask, error)
	// RejectUnstarted compares the snapshot and verifies empty create lineage
	// in the same write that closes the pending admission.
	RejectUnstarted(context.Context, repoport.Snapshot) error
	// Release compares the owner's exact selection and records only its time.
	Release(context.Context, repoport.ReleaseTaskParams) (uint64, error)
	FindOperation(ctx context.Context, operationID string) (*repoport.OperationRecord, error)
	FindTask(ctx context.Context, taskID string) (*repoport.Snapshot, error)
	Close() error
}
