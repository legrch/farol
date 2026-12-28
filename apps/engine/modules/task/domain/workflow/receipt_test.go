package workflow

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// A record must answer the exact operation it was read for; these cases pin
// every branch of Answers so the service keeps the same accept and refuse set.
func TestRecordAnswersOnlyItsOwnOperation(t *testing.T) {
	codex := task.Reference{ThreadID: "thread-1", TurnID: "turn-1"}
	claude := task.Reference{SessionID: "session-1", InvocationID: "invocation-1"}
	known := func(action string, outcome State, reference task.Reference) Record {
		return Record{Found: true, TaskID: "task-1", OperationID: "op-1", Action: action, State: ReceiptKnown, Outcome: outcome, Reference: reference}
	}
	cases := []struct {
		name   string
		record Record
		task   string
		op     string
		action string
		want   bool
	}{
		{"not found and empty", Record{}, "task-1", "op-1", "create", true},
		{"not found with a task", Record{TaskID: "task-1"}, "task-1", "op-1", "create", false},
		{"not found with an output", Record{Output: "x"}, "task-1", "op-1", "create", false},
		{"not found with a cancel request", Record{CancelRequested: true}, "task-1", "op-1", "cancel", false},
		{"other task", known("create", Running, codex), "task-2", "op-1", "create", false},
		{"other operation", known("create", Running, codex), "task-1", "op-2", "create", false},
		{"other action", known("create", Running, codex), "task-1", "op-1", "cancel", false},
		{"state outside the three", Record{Found: true, TaskID: "task-1", OperationID: "op-1", Action: "create", State: ReceiptState("bogus"), Reference: codex}, "task-1", "op-1", "create", false},
		{"refused without a reference", Record{Found: true, TaskID: "task-1", OperationID: "op-1", Action: "create", State: ReceiptRefused}, "task-1", "op-1", "create", true},
		{"unknown without a reference", Record{Found: true, TaskID: "task-1", OperationID: "op-1", Action: "create", State: ReceiptUnknown}, "task-1", "op-1", "create", true},
		{"known without a reference", Record{Found: true, TaskID: "task-1", OperationID: "op-1", Action: "create", State: ReceiptKnown, Outcome: Running}, "task-1", "op-1", "create", false},
		{"known with both references", known("create", Running, task.Reference{ThreadID: "thread-1", TurnID: "turn-1", SessionID: "session-1", InvocationID: "invocation-1"}), "task-1", "op-1", "create", false},
		{"known session without invocation", known("create", Running, task.Reference{SessionID: "session-1"}), "task-1", "op-1", "create", false},
		{"known with a Claude reference", known("create", Running, claude), "task-1", "op-1", "create", true},
		{"deliver with running", known("deliver", Running, codex), "task-1", "op-1", "deliver", true},
		{"deliver with any outcome", known("deliver", Cancelled, claude), "task-1", "op-1", "deliver", true},
		{"cancel without the request flag", known("cancel", Running, codex), "task-1", "op-1", "cancel", false},
		{"cancel requested and running", func() Record {
			r := known("cancel", Running, codex)
			r.CancelRequested = true
			return r
		}(), "task-1", "op-1", "cancel", true},
		{"cancel requested with completed", func() Record {
			r := known("cancel", Completed, codex)
			r.CancelRequested = true
			return r
		}(), "task-1", "op-1", "cancel", false},
		{"create with running", known("create", Running, codex), "task-1", "op-1", "create", true},
		{"create with completed", known("create", Completed, codex), "task-1", "op-1", "create", true},
		{"create with failed", known("create", Failed, codex), "task-1", "op-1", "create", true},
		{"create with cancelled", known("create", Cancelled, codex), "task-1", "op-1", "create", true},
		{"create with needs input", known("create", NeedsInput, codex), "task-1", "op-1", "create", true},
		{"create with an unknown outcome", known("create", Unknown, codex), "task-1", "op-1", "create", false},
		{"create with an empty outcome", known("create", "", codex), "task-1", "op-1", "create", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.record.Answers(tc.task, tc.op, tc.action); got != tc.want {
				t.Fatalf("Answers(%q, %q, %q) = %v, want %v", tc.task, tc.op, tc.action, got, tc.want)
			}
		})
	}
}
