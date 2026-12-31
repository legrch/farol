package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// AdmissionJournal extends the existing Task journal with an atomic revoke CAS.
// Invalidate compares the complete task revision and admission binding, changes
// only admission state to revoked, retains Pending/provider evidence/operations,
// and increments revision. A failure may follow publication and never allows a
// retry or positive admission. No method may acquire Computer or call providers.
type AdmissionJournal interface {
	Journal
	Invalidate(context.Context, Snapshot) error
	// Fenced and Unreadable answer from memory, without waiting for a writer or
	// doing IO, and never turn false again. Fenced means nothing more can be
	// published; Unreadable means a read of the retained state has failed.
	Fenced() bool
	Unreadable() bool
	// List names every retained task and changes nothing.
	List(context.Context) ([]ProfileTask, error)
	// RejectUnstarted compares the snapshot and verifies empty create lineage
	// in the same write that closes the pending admission.
	RejectUnstarted(context.Context, Snapshot) error
	// Release compares the owner's exact selection and records only its time.
	Release(context.Context, ReleaseParams) (uint64, error)
}

type ReleaseParams struct {
	// Owner is the ID of the owner whose selection Target is.
	Owner  string
	Target task.Release
	// At is in Unix milliseconds.
	At uint64
}
