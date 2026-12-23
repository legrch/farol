package settings

import (
	"slices"

	"github.com/legrch/farol/modules/computer/domain/mutation"
)

// Reconciled is the durable final record of an operation whose outcome was
// unknown, looked up again. Looking it up runs nothing.
type Reconciled struct {
	OperationID string
	Phase       mutation.Phase
}

// Confirm clears the unknown file effect once the original operation is known
// to have completed or failed. No other rule clears it: verification of access
// says nothing about that operation. The saved mark names neither a folder nor
// an operation, so only the caller can tell that the record is the original's.
func Confirm(state State, original Reconciled) (Delta, error) {
	known := original.Phase == mutation.Completed || original.Phase == mutation.Failed
	if !state.Step.OutcomeUnknown || original.OperationID == "" || !known {
		return Delta{}, InputInvalid
	}
	next := revise(state)
	next.Step.OutcomeUnknown = false
	return settle(state, advance(state, next)), nil
}

// Operation is the binding a file operation was admitted under.
type Operation struct {
	OperationID, WorkspaceID   string
	RelativePath, BeforeSHA256 string
	ComputerGeneration         uint64
}

// Settlement is one reconciled operation beside what is still unresolved. Open
// must name every unresolved operation, the original among them; a caller that
// cannot know all of them must not ask.
type Settlement struct {
	Original Operation
	Open     []Operation
	// Revision is the settings revision the open operations were read at.
	Revision uint64
	Phase    mutation.Phase
	// Durable says the outcome was read back from the durable record. One that
	// lives only in memory, as after a failed save, settles nothing.
	Durable bool
}

// Reconcile is the guard every confirmation passes. Only an operation that is
// still open under exactly its own binding, at the revision it was read at,
// with a durable final record may be confirmed, so a late confirmation of an
// earlier operation cannot clear the mark a later one set. The mark is one for
// all of them: it stays while another operation is open.
func Reconcile(state State, s Settlement) (Delta, error) {
	if state.Revision != s.Revision || !s.Durable || !slices.Contains(s.Open, s.Original) {
		return Delta{}, InputInvalid
	}
	if len(s.Open) != 1 {
		return Delta{}, nil
	}
	return Confirm(state, Reconciled{OperationID: s.Original.OperationID, Phase: s.Phase})
}
