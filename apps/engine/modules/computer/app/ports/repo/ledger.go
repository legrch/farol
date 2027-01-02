package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// Ledger is the operation ledger of one Computer root as the owner of one
// attempt kind A reaches it: the connector mutation and process services each
// keep their attempts on its records. The zero A is no attempt of that kind.
//
// The ledger has one Gate. Admit and With take it, and every callback runs
// with it held: a callback must not claim, block or do IO, and must not call
// the Ledger again. Admit claims only after it has released the Gate.
type Ledger[A comparable] interface {
	// AdmitOperation decides one admission and, when Decide admits, inserts the pending
	// record of the attempt in the same critical section. It then releases
	// the Gate and claims the operation ID in the root's one claim set. A
	// refusal inserts and claims nothing and returns a nil error. An admitted
	// record whose claim is refused stays pending, and Admit returns the
	// claim's refusal with ledger.Admitted: its caller must finish it. An
	// admission without an attempt or a Decide is a programming error and
	// panics; it inserts and claims nothing.
	AdmitOperation(context.Context, LedgerAdmission[A]) (ledger.Refusal, error)
	// WithGate runs fn once with the Gate held.
	WithGate(fn func(LedgerHeld[A]))
}

// LedgerAdmission is one attempt to admit. Decide runs with the Gate held
// and returns the refusal; ledger.Admitted inserts.
type LedgerAdmission[A comparable] struct {
	OperationID string
	Attempt     A
	Decide      func(LedgerHeld[A]) ledger.Refusal
}

// AttemptResult holds the value in an existing record, including the zero value.
type AttemptResult[A comparable] struct {
	Value A
}

// LedgerHeld is the ledger with its Gate held. It is valid only inside the
// callback that received it.
type LedgerHeld[A comparable] interface {
	// Attempt returns nil for a missing record. A record without an attempt
	// of this kind holds the zero A.
	Attempt(id string) *AttemptResult[A]
	// Entry is the operation's record as the ledger's rules read it.
	Entry(id string) ledger.Entry
	// Failure is the error the operation's record keeps, if any.
	Failure(id string) error
	// Finish ends the operation's pending attempt with its outcome.
	Finish(LedgerFinishParams)
	// Fail keeps a later error on the record without changing its phase.
	Fail(FailParams)
	// Settle sets only whether the record is settled.
	Settle(SettleParams)
	// State is the ledger's admission state, valid while the Gate is held.
	State() *ledger.State
	// Len is the number of records.
	Len() int
	// Entries yields every record's entry.
	Entries() ledger.Entries
	// Attempts yields every operation ID with an attempt of this kind, in no
	// fixed order.
	Attempts() func(yield func(string, A) bool)
}

type LedgerFinishParams struct {
	ID      string
	Outcome ledger.Outcome
}

type FailParams struct {
	ID  string
	Err error
}

type SettleParams struct {
	ID      string
	Settled bool
}
