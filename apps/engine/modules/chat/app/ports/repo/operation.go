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
	// An empty journal has no record and no error.
	FindOperation(ctx context.Context) (*operation.Record, error)
	// SaveOperation replaces the record of the journal. Success means that it is stored
	// and durable. A nil hold is no hold. A save that was not made for a lost
	// hold also matches the hold's own error.
	SaveOperation(context.Context, SaveOperationParams) error
	// PersistOperation makes durable what the journal already holds, so that a record
	// that only could be read is not taken for one that survives a crash.
	PersistOperation(ctx context.Context) error
}

type SaveOperationParams struct {
	Next operation.Record
	Hold OperationHold
}
