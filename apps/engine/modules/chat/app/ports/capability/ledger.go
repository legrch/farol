package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// Ledger is the one ledger of one-shot operations. Its failures say by their
// kind whether something may have been written: a failure of kind
// failure.Refused wrote nothing, one of kind failure.Unknown may have. A done
// Intent does not by itself permit a Send: only the granted one does.
type Ledger interface {
	// Prepare records that a preview may be sent.
	Prepare(context.Context, PrepareLedgerParams) (operation.Record, error)
	// Intent marks that a Send may follow and permits the one Send only where it
	// answers granted.
	Intent(ctx context.Context, id string) (*IntentResult, error)
	// Discard ends a preview that was never sent.
	Discard(ctx context.Context, id string) (operation.Record, error)
	// Retain keeps how an operation ended until the owner has it.
	// beforeDispatch says that it stopped before its intent, so nothing was sent.
	Retain(context.Context, RetainLedgerParams) (operation.Record, error)
	// Acknowledge says that a retained result was delivered.
	Acknowledge(ctx context.Context, id string) (operation.Record, error)

	// An empty journal has no record and no error.
	FindRecord(ctx context.Context) (*operation.Record, error)
	// Recover opens the journal for changes, once, at the start of the app.
	Recover(context.Context, RecoverLedgerParams) (*LedgerRecovery, error)
}

type PrepareLedgerParams struct {
	ID   string
	Kind operation.Kind
}

type IntentResult struct {
	Record  operation.Record
	Granted bool
}

type RetainLedgerParams struct {
	ID             string
	Result         operation.Result
	BeforeDispatch bool
}

type RecoverLedgerParams struct {
	Fresh     bool
	Partition string
}

// Shared is the ledger as the saved conversation asks about the shared journal.
type Shared interface {
	FindRecord(ctx context.Context) (*operation.Record, error)
	// Dismiss gives up the delivery of an unsettled operation and names it; it
	// names none where it wrote nothing.
	Dismiss(ctx context.Context) (*DismissResult, error)
}

type DismissResult struct {
	Record    operation.Record
	Dismissed string
}

// LedgerRecovery has the result that still waits for delivery, if Outstanding.
type LedgerRecovery struct {
	ObservationUnknown bool
	Record             operation.Record
	Outstanding        bool
}
