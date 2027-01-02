package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// AdmissionJournal extends the existing Task journal with what the owner of an
// admission asks of it. A failed write may have been published and never allows
// a retry or positive admission. No method may acquire Computer or call
// providers.
type AdmissionJournal interface {
	Journal
	// IsFenced and Unreadable answer from memory, without waiting for a writer or
	// doing IO, and never turn false again. Fenced means nothing more can be
	// published; Unreadable means a read of the retained state has failed.
	IsFenced() bool
	IsUnreadable() bool
	// ListTasks names every retained task and changes nothing.
	ListTasks(context.Context) ([]ProfileTask, error)
	// RejectUnstartedTask compares the snapshot and verifies empty create lineage
	// in the same write that closes the pending admission.
	RejectUnstartedTask(context.Context, Snapshot) error
	// ReleaseTask compares the owner's exact selection and records only its time.
	ReleaseTask(context.Context, ReleaseTaskParams) (uint64, error)
}

// ProfileAdmissions is the admission journal of one profile lifetime, which
// ends with that lifetime.
type ProfileAdmissions interface {
	AdmissionJournal
	Close() error
}

type ReleaseTaskParams struct {
	// Owner is the ID of the owner whose selection Target is.
	Owner  string
	Target task.Release
	// At is in Unix milliseconds.
	At uint64
}
