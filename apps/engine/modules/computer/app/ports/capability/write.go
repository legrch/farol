package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

type WriteFindParams struct {
	Operation string
	Workspace string
	Path      string
	Caller    identity.Client
}

// Writes are the attempts of the connector's edits on the root's operation
// ledger, as the connector's mutation operations use them. Each method reads the
// mutation owner once, and what it answers keeps that ledger.
type Writes interface {
	// Ready reports that the root has its own ledger and that it can be read
	// now. Without that the caller refuses the operation. The ledger may still
	// go away afterwards, and Begin and Find then refuse by themselves.
	Ready() bool
	// Begin admits one attempt and claims its operation ID. After an error the
	// caller runs nothing and finishes nothing: the ID was refused, or a
	// refused claim finished the attempt here. A started attempt has to be
	// finished by the caller.
	Begin(context.Context, WriteAttempt) (StartedWrite, error)
	// Find is one look at the ledger for the operation on workspace and path.
	// After an error the caller discloses nothing: the operation is of another
	// target or kind, is still in progress, or the ledger cannot be read.
	Find(WriteFindParams) (FoundWrite, error)
}

// WriteAttempt is what one edit is admitted with.
type WriteAttempt struct {
	Client      identity.Client
	OperationID string
	Workspace   string
	Path        string
	// Generation is the Computer generation the edit is admitted under.
	Generation uint64
}

type WriteFinishParams struct {
	Engine  MutationAttempt
	Err     error
	Settled bool
}

// StartedWrite is one admitted attempt.
type StartedWrite interface {
	// Finish ends the attempt, once, and the caller does nothing with it
	// afterwards. Engine is nil where none was entered; Settled says that
	// nothing is left to settle.
	Finish(WriteFinishParams)
}

// FoundWrite is one operation as one look at the ledger finds it.
type FoundWrite interface {
	// Missing: the ledger holds no attempt. The caller reads the journal and
	// then asks Appeared.
	Missing() bool
	// Earlier: the journal's record answers, as for a cold owner.
	Earlier() bool
	// Engine is the engine the attempt retained, nil for none. An attempt
	// without one answers its Failure, and without that either is refused.
	Engine() MutationAttempt
	// Failure is the error the ledger retains for the attempt.
	Failure() error
	// Appeared reports, for a missing attempt, that the ledger holds one now.
	// The caller asks under current read authority and looks again with Find
	// before it discloses anything.
	Appeared() bool
	// Settle settles the attempt that was looked at, and only while the ledger
	// still holds the same one. The caller asks after it read a durable
	// terminal result of it.
	Settle()
}
