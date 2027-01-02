package ledger

import "github.com/legrch/farol/apps/engine/modules/computer/domain/identity"

// Disposition is how settled a ledger is for a connector recovery.
type Disposition string

const (
	// Unavailable: the ledger cannot be judged, or its reservation is not the
	// one asked about.
	Unavailable Disposition = "unavailable"
	// OperationUnknown: some attempt's outcome is uncertain.
	OperationUnknown Disposition = "operation_unknown"
	// PendingOperation: some attempt is still in progress.
	PendingOperation Disposition = "pending_operation"
	// SettledLedger: every attempt is settled.
	SettledLedger Disposition = "settled"
)

// Recovery is what a disposition reads besides the records.
type Recovery struct {
	Client identity.Client
	// Ready: the ledger has its repository, workspace and digester.
	Ready bool
	State State
	// Reserved is the reservation the caller expects to hold.
	Reserved bool
}

// Dispose judges this client's records and all Settings edits. Settlement is
// retained state, never a lack of telemetry. The first uncertain record
// decides; otherwise any pending one does.
func Dispose(r Recovery, entries Entries) Disposition {
	if !r.Client.Valid() || !r.Ready || r.State.Frozen || r.State.DrainingFor(r.Client) || r.State.Retired != nil {
		return Unavailable
	}
	if (r.State.Reserved == r.Client) != r.Reserved {
		return Unavailable
	}
	pending, unknown := false, false
	entries(func(e Entry) bool {
		switch {
		case e.Missing || (e.Edit == nil && !e.Client.Valid()):
			unknown = true
		case e.foreign(r.Client):
			return true
		case e.Process != nil && e.Process.Unknown:
			unknown = true
		case e.Process != nil && (e.Process.Busy || e.Phase == Pending):
			pending = true
		case e.Phase == Pending:
			pending = true
		case e.Phase != Settled:
			unknown = true
		}
		return !unknown
	})
	switch {
	case unknown:
		return OperationUnknown
	case pending:
		return PendingOperation
	default:
		return SettledLedger
	}
}
