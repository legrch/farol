package handoff

import (
	"reflect"
	"testing"

	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// The receipt of an operation that is only looked up is no outcome of the look.
func TestAnOperationIsToldWithItsReceipt(t *testing.T) {
	for _, state := range []task.ReceiptState{task.Known, task.Uncertain, task.Rejected} {
		tasks := &scripted{recalled: &handoffsvc.ReadOperationResult{
			OperationID: "operation",
			TaskID:      id24,
			Action:      task.Create,
			Accepted:    true,
			Receipt: task.Receipt{
				State: state,
				Code:  "CODE",
				Reference: task.Reference{
					SessionID:    "session",
					ThreadID:     "thread",
					TurnID:       "turn",
					InvocationID: "invocation",
				},
				Lifecycle:       task.Completed,
				Result:          "done \xff",
				CancelRequested: true,
			},
		}}
		answers(t, call(t, methods(tasks), "task.handoff.operation", "", map[string]string{"operationId": "operation"}, nil), "ok",
			`{"operationId":"operation","action":"create","taskId":"`+id24+`","accepted":true,"receipt":{"state":"`+string(state)+`","code":"CODE",`+
				`"reference":{"sessionId":"session","threadId":"thread","turnId":"turn","invocationId":"invocation"},"lifecycle":"completed","result":"done �","cancelRequested":true}}`)
		if !reflect.DeepEqual(tasks.asked, handoffsvc.ReadOperationQuery{OperationID: "operation"}) {
			t.Fatal(tasks.asked)
		}
	}
}
