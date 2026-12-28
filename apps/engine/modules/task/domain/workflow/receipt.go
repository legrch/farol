package workflow

import "github.com/legrch/farol/apps/engine/modules/task/domain/task"

type ReceiptState string

const (
	ReceiptKnown   ReceiptState = "known"
	ReceiptUnknown ReceiptState = "outcome_unknown"
	ReceiptRefused ReceiptState = "refused"
)

// Record comes from the original Task operation, not a latest-task guess.
// Found=false is allowed only after a known successful missing-operation query.
type Record struct {
	Found                       bool
	TaskID, OperationID, Action string
	State                       ReceiptState
	Outcome                     State
	Reference                   task.Reference
	Output                      string
	CancelRequested             bool
}

type Followup struct {
	TaskID, OperationID, ExpectedDispatchID, Message string
	Resume                                           bool
}
