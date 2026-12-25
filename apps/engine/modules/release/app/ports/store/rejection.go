package store

import (
	"context"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// HelperTargetRejectionRepository writes the existing rejected-target.json for
// one immutable full operation. It borrows the exact operation directory and
// original JournalAdmission owner/gate through actual return, with no new lock,
// journal or startup authority. Expected identity is a comparison value only.
// The implementation rechecks the actual fixed owned failed.app directory,
// creates the record once without replacement, syncs and reads it back under
// the captured original deadline. Copies share one consumed attempt before
// I/O or cancellation; failed/unknown attempts never authorize another write.
// Persistence/cleanup uncertainty remains in that same owner's retained state
// across Close/readback/new consumers. Borrowed handles remain caller-owned.
type HelperTargetRejectionRepository interface {
	Record(context.Context, release.HelperIdentity) error
}

// UpdaterRejection is the opened target rejection record; Close releases it.
type UpdaterRejection interface {
	HelperTargetRejectionRepository
	Close() error
}
