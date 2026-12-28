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

// Answers reports whether the record is a valid answer to the operation it was
// read for. A record that was not found must be empty; a known one names exactly
// one kind of reference and an outcome its action can have.
func (r Record) Answers(taskID, operationID, action string) bool {
	if !r.Found {
		return r == (Record{})
	}
	if r.TaskID != taskID || r.OperationID != operationID || r.Action != action ||
		(r.State != ReceiptKnown && r.State != ReceiptUnknown && r.State != ReceiptRefused) {
		return false
	}
	if r.State != ReceiptKnown {
		return true
	}
	codex := ID(r.Reference.ThreadID) && ID(r.Reference.TurnID) && r.Reference.SessionID == "" && r.Reference.InvocationID == ""
	claude := ID(r.Reference.SessionID) && ID(r.Reference.InvocationID) && r.Reference.ThreadID == "" && r.Reference.TurnID == ""
	if !codex && !claude {
		return false
	}
	if action == "deliver" {
		return true
	}
	if action == "cancel" {
		return r.CancelRequested && r.Outcome == Running
	}
	return r.Outcome == Running || r.Outcome == Completed || r.Outcome == Failed || r.Outcome == Cancelled || r.Outcome == NeedsInput
}

type Followup struct {
	TaskID, OperationID, ExpectedDispatchID, Message string
	Resume                                           bool
}
