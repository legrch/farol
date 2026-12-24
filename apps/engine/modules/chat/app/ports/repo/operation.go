package repo

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Why the ledger of one-shot ChatGPT operations was not read or written. A
// caller decides with errors.Is; the texts are for a person.
var (
	ErrOperationUnsafe     = errors.New("stored ChatGPT operations are not private")
	ErrOperationCorrupt    = errors.New("stored ChatGPT operations are corrupt")
	ErrOperationUnreadable = errors.New("stored ChatGPT operations cannot be read")
	// A save that fails matches exactly one of these two. ErrOperationUnsaved
	// says that the old record is certainly still stored; everything else must
	// be taken as ErrOperationUnknown.
	ErrOperationUnsaved = errors.New("ChatGPT operation was not saved")
	ErrOperationUnknown = errors.New("ChatGPT operation may have been saved")
)

// OperationHold is what a save needs of an exclusion its caller holds: proof,
// directly before the new record takes effect, that the caller is still the one
// holder.
type OperationHold interface {
	Verify() error
}

// Operations is where the ledger is stored. It keeps no record and excludes no
// other writer: one owner orders the calls.
type Operations interface {
	// Load reports found false, and no error, for a journal that holds nothing.
	Load(ctx context.Context, journal operation.Journal) (held operation.Record, found bool, err error)
	// Save replaces the record of the journal. Success means that it is stored
	// and durable. A nil hold is no hold. A save that was not made for a lost
	// hold also matches the hold's own error.
	Save(ctx context.Context, journal operation.Journal, next operation.Record, hold OperationHold) error
	// Persist makes durable what the journal already holds, so that a record
	// that only could be read is not taken for one that survives a crash.
	Persist(ctx context.Context, journal operation.Journal) error
	// History is every deep-test attempt. One that cannot be read, or a history
	// past its bounds, refuses all of it.
	History(ctx context.Context) (operation.History, error)
}

// SharedOperation is the shared journal as the saved conversation asks the
// ledger's owner about it.
type SharedOperation interface {
	// Read reports found false, and no error, for a journal that holds nothing.
	Read(ctx context.Context) (held operation.Record, found bool, err error)
	// Dismiss gives up the delivery of an unsettled operation and names it; it
	// names none where it wrote nothing. An error of kind failure.Unknown may
	// have written.
	Dismiss(ctx context.Context) (dismissed string, err error)
}
