package repo

import (
	"github.com/legrch/farol/modules/task/domain/task"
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
	Close() error
}
