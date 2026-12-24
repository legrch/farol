package repo

import (
	"context"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// JournalRepository stores the existing alpha journal for one immutable full
// operation. CompareAndSwap success proves this call's completed persistence
// sequence only. The application owns phase transitions and dispatch policy.
// Close releases repository descriptors only, never the borrowed admission.
type JournalRepository interface {
	Read(context.Context) (*release.JournalView, error)
	CompareAndSwap(context.Context, string, release.Journal) (*release.JournalView, error)
	Close() error
}

// HelperJournalRepository borrows the existing operation journal and exclusion
// owner; it is not a second journal, admission source or recovery authority.
// Trusted composition retains the repository and its admission through the
// helper runtime's actual synchronous return, including cancellation.
type HelperJournalRepository interface {
	JournalRepository
	// ReadHelper preserves the original helper's 8192-byte input boundary.
	// It requires an original absolute context deadline, checks it independently
	// of timer delivery before native I/O and after actual return, and refuses
	// oversized input before parsing. The same directory/operation binding and
	// physical read checks apply as Read. An expired observation is not success.
	// It never writes, repairs, clears retained uncertainty or grants dispatch.
	ReadHelper(context.Context) (*release.JournalView, error)
}

// UpdaterJournal is the opened operation journal; Close releases it.
type UpdaterJournal interface {
	HelperJournalRepository
	Close() error
}
