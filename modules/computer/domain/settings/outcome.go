package settings

import "github.com/legrch/farol/modules/computer/domain/mutation"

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
