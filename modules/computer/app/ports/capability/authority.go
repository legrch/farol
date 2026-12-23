package capability

import (
	"context"
	"time"

	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/document"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

// The owners around one change of the Computer's authority, as its owner uses
// them. Every one is in process: no step of a stop asks the desktop anything
// but what Admissions already holds.

// AuthorityRecords is the settings document's owner as a change uses it.
type AuthorityRecords interface {
	// Current is the document, nil where the settings cannot be shown. It waits
	// for no turn.
	Current(context.Context) *document.Object
	// Stop writes the stopped document of an original stop in one turn of that
	// owner. The receipt is that of a RecordDone alone.
	Stop(context.Context, StoppedPublication) (Recorded, journal.StopSettingsReceipt)
}

// StoppedPublication is what the stopped document is written over.
type StoppedPublication struct {
	Selection settings.Selection
	At        time.Time
	// Admit records the intent before any save.
	Admit func(context.Context, journal.StopSettingsPlan) error
	// Current says the stop may still write. It is asked inside the turn.
	Current func() bool
}

// OriginalStops is the owner of the durable record of original stops.
type OriginalStops interface {
	Status(context.Context) (journal.StopLedger, error)
	Begin(context.Context, journal.StopRequest) (journal.StopEntry, bool, error)
	Advance(
		ctx context.Context, parentID string, phase journal.StopPhase,
		closure *journal.StopClosure, plan *journal.StopSettingsPlan,
		saved *journal.StopSettingsReceipt, cleanup *journal.StopCleanupReceipt,
	) (journal.StopEntry, error)
}

// WorkspaceContinuity says a change of a folder's identity is still recorded.
type WorkspaceContinuity interface {
	Pending(context.Context) (bool, error)
}

// ConfirmedStop names a stop the lifecycle confirmed in this lifetime.
type ConfirmedStop struct{ LifecycleID, StopRevision, PreparationRevision string }

// ExecutionLifecycle is the owner of the processes that execute Computer
// calls.
type ExecutionLifecycle interface {
	// HasUnconfirmedStop reports a stop that was asked for and never confirmed.
	HasUnconfirmedStop(context.Context) (bool, error)
	BeginStop(context.Context) error
	WaitForStop(context.Context) error
	ConfirmStop(context.Context) error
	// ConfirmedStop is the confirmation of the last BeginStop; false where
	// there is none.
	ConfirmedStop() (ConfirmedStop, bool)
}

// Closure is the original acknowledgement of one close of the connector.
type Closure struct{ OperationID, Digest, BackendGeneration, RuntimeID string }

// ExecutionConnector is the connector as a change of the authority asks about
// it and stops it.
type ExecutionConnector interface {
	Running() bool
	// Busy reports a task that holds the connector's one slot.
	Busy() bool
	// Starting reports a start in progress. A start holds the slot, so Starting
	// implies Busy.
	Starting() bool
	// Unresolved reports an earlier process effect of unknown outcome.
	Unresolved() bool
	// Claim takes the slot, so that no start, check or verification runs; false
	// where another task holds it.
	Claim() (release func(), ok bool)
	// Binding is the running connector's; false where none runs.
	Binding() (connector.Binding, bool)
	// Stop ends the tunnel process.
	Stop(context.Context) error
	// Close closes what the connector serves and then the connector itself,
	// under the original stop. A close that left no receipt answers the zero
	// Closure.
	Close(ctx context.Context, parentID string) (Closure, error)
}

// Admissions is what the desktop's own admissions say, as this process holds it.
type Admissions interface {
	// Closed reports a Quit or an installed update.
	Closed() bool
	AgentActive() bool
}
