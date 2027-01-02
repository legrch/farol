package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Profile serves tasks that no Chat turn started, over the one journal
// and the one set of clients of a profile lifetime.
type Profile interface {
	// Claim takes an operation for one call and keeps its caller for the check
	// before the provider is written to. It refuses with ErrHandoffHeld.
	Claim(ClaimParams) (release func(), err error)
	// Claimed reports an operation still held by a caller.
	Claimed(operationID string) bool
	// Hold lets one change or observation in at a time, so that what was read
	// from the journal still holds when the next intent is stored.
	Hold(context.Context) (release func(), err error)
	// TryHold is Hold without the wait: nil while another call is inside.
	TryHold(context.Context) (release func())
	// Dispatch runs a claimed effect once, to its end also when the call that
	// asked is gone: a write the journal cannot finish fences it. An answer means
	// the intent is in the journal; an error other than domain.ErrUnknown means
	// nothing happened. A cancel needs no client that worked before, and a
	// continue may get a later epoch than the scope names.
	Dispatch(context.Context, DispatchParams) (task.Receipt, error)
	// Read runs read over the observing client, which cannot change a task. A
	// client answers domain.ErrUnknown when it cannot read, and connects only once,
	// so read then runs again over a new one unless it had that already. Its context
	// ends with the call: whoever uses the route takes one that does not, for a
	// write or a read of the journal that is cut short fences it.
	Read(ctx context.Context, scope HandoffScope, read func(context.Context, HandoffTurn, SelectedJournal) error) error
	// Evidence reads what one exact ended turn reported, over a client opened for
	// this read alone and closed after it. It takes no turn at the turnstile.
	Evidence(context.Context, EvidenceParams) (task.TurnEvidence, error)
	// Standing says whether this run still holds the turn's admission. An unknown
	// outcome ends it for the run, also when the outcome is learned later.
	Standing(context.Context, task.CurrentBinding) bool
	// Journal is the one journal of the lifetime.
	Journal() ProfileJournal
	// Close fences every route, closes each client once and the journal last. It
	// answers every caller with that one outcome, and domain.ErrUnknown to one that
	// leaves before it is there.
	Close(context.Context) error
}

type ClaimParams struct {
	OperationID string
	Caller      HandoffCaller
}

type DispatchParams struct {
	Scope  HandoffScope
	Effect HandoffEffect
}

type EvidenceParams struct {
	Scope HandoffScope
	At    task.Reference
}
