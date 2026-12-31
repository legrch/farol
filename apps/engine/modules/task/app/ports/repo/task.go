package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type Snapshot struct {
	Task     task.Task
	Revision uint64
	Pending  string
}

type OperationRecord struct {
	Reservation task.NativeReservation
	Events      task.EventLog
	Intent      task.Intent
	Lineage     task.Reference
	Receipt     task.Receipt
	Settled     bool
}

type Admission struct {
	Operation OperationRecord
	Snapshot  Snapshot
	Claimed   bool
}

// Every mutation below is atomic and durable before returning success. Errors may
// follow publication. None authorize dispatch/replay. No timestamps/PID lock stealing.
// Admit compares revision, rejects a pending intention, binds global operation ID
// to the full intent digest, and serializes changes to one task. On Create it also
// reserves TaskID. Admit also persists the prepared Task.Admission atomically
// with the intention; for a continuation it preserves the old provider result.
// An existing identical operation is returned without claiming. Finish persists
// the final admission state with its receipt. Observe may close, never activate
// admission; revoked state cannot be overwritten by late completion.
// Progress extends only the pending operation's same-session lineage. For a new
// continuation its new turn does not overwrite old retained result identity.
// Finish stores the receipt and snapshot together and clears Pending only for a
// known/rejected outcome. Uncertain outcomes keep the mutation fence. Observe
// compares revision and exact dispatch reference; it must not settle Pending.
// Observe also retains terminal evidence by DispatchID before a later follow-up
// replaces the latest task view. A later running observation cannot overwrite it.
//
// AdmitStop admits a stop in the place of a message or an earlier stop whose
// outcome is unknown. One update settles that one as never known and stores the
// stop as Admit does, or changes nothing. That the turn was seen to run is the
// caller's to know.
//
// RecordEvent appends bounded metadata to the EXISTING operation atomically.
// Unknown publication fences writes; repeating an effect is never authorized.
// Events cannot change receipt, lineage, task admission, pending or result state.
type Journal interface {
	Lookup(context.Context, string) (*OperationRecord, error)
	Read(context.Context, string) (*Snapshot, error)
	Admit(context.Context, AdmitParams) (*Admission, error)
	Progress(context.Context, ProgressParams) error
	Finish(context.Context, FinishParams) error
	Observe(context.Context, ObserveParams) error
	AdmitStop(context.Context, AdmitStopParams) (*Admission, error)
	RecordEvent(context.Context, task.ExecutionEvent) error
}

type AdmitParams struct {
	Intent task.Intent
	// Revision is the one the caller read; Prepared is the task stored with Intent.
	Revision uint64
	Prepared task.Task
}

type ProgressParams struct {
	OperationID string
	Lineage     task.Reference
}

type FinishParams struct {
	OperationID string
	Receipt     task.Receipt
	Task        task.Task
}

type ObserveParams struct {
	// Snapshot is what the caller read; Task is the one to store over it.
	Snapshot Snapshot
	Task     task.Task
}

type AdmitStopParams struct {
	Intent   task.Intent
	Revision uint64
	Prepared task.Task
	// Replaced is the ID of the pending operation whose place the stop takes.
	Replaced string
}

// TurnJournal is the journal as one turn's service works over it.
type TurnJournal interface {
	Journal
	// LookupRetained is selected task-local read access to older dispatches. It
	// never renews the old admission or provides another operation's execution
	// capability.
	LookupRetained(context.Context, string) (*OperationRecord, error)
}
