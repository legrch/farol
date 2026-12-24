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
	// Admit decides one admission and, when Decide admits, inserts the pending
	// record of the attempt in the same critical section. It then releases
	// the Gate and claims the operation ID in the root's one claim set. A
	// refusal inserts and claims nothing and returns a nil error. An admitted
	// record whose claim is refused stays pending, and Admit returns the
	// claim's refusal with ledger.Admitted: its caller must finish it. An
	// admission without an attempt or a Decide is a programming error and
	// panics; it inserts and claims nothing.
	Admit(context.Context, LedgerAdmission[A]) (ledger.Refusal, error)
	// With runs fn once with the Gate held.
	With(fn func(LedgerHeld[A]))
}

// RunToken identifies one self-test run on the records it admits. Only its
// address is compared; it carries no authority and no state. It has a field
// so that two tokens never share an address.
type RunToken struct{ _ byte }

// LedgerAdmission is one attempt to admit. Decide runs with the Gate held
// and returns the refusal; ledger.Admitted inserts. Owner is the self-test
// run the new record keeps, or nil.
type LedgerAdmission[A comparable] struct {
	OperationID string
	Attempt     A
	Owner       *RunToken
	Decide      func(LedgerHeld[A]) ledger.Refusal
}

// LedgerHeld is the ledger with its Gate held. It is valid only inside the
// callback that received it.
type LedgerHeld[A comparable] interface {
	// Attempt is the operation's attempt of this kind, the zero A for none,
	// and whether the operation has any record at all.
	Attempt(id string) (A, bool)
	// Entry is the operation's record as the ledger's rules read it.
	Entry(id string) ledger.Entry
	// Failure is the error the operation's record keeps, if any.
	Failure(id string) error
	// Finish ends the operation's pending attempt with its outcome.
	Finish(id string, outcome ledger.Outcome)
	// Fail keeps a later error on the record without changing its phase.
	Fail(id string, err error)
	// Settle sets only whether the record is settled.
	Settle(id string, settled bool)
	// State is the ledger's admission state, valid while the Gate is held.
	State() *ledger.State
	// ScratchPending reports a self-test scratch admission in progress.
	ScratchPending() bool
	// Len is the number of records.
	Len() int
	// Entries yields every record's entry.
	Entries() ledger.Entries
	// Attempts yields every operation ID with an attempt of this kind, in no
	// fixed order.
	Attempts() func(yield func(string, A) bool)
	// Records yields every operation ID with its entry and the self-test run
	// its record keeps, nil for none, in no fixed order.
	Records() func(yield func(string, ledger.Entry, *RunToken) bool)
}
