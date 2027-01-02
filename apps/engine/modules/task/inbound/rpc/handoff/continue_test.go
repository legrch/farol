package handoff

import (
	"reflect"
	"testing"

	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
)

func TestAContinueNamesTheNextTurn(t *testing.T) {
	tasks, body := &scripted{}, change("task.handoff.continue")
	answers(t, call(t, methods(tasks), "task.handoff.continue", "operation", body, nil), "ok",
		`{"taskId":"t-0123456789abcdef01234567","dispatchId":"operation","accepted":true,"receipt":{"state":"known","code":"","reference":{},"result":"","cancelRequested":false}}`)
	if !reflect.DeepEqual(tasks.asked, handoffsvc.ContinueHandoffCommand{
		OperationID:    "operation",
		DeadlineMillis: body["deadlineMillis"],
		TaskID:         id24,
		DispatchID:     "dispatch",
		Message:        "go on",
	}) {
		t.Fatal(tasks.asked)
	}
}
