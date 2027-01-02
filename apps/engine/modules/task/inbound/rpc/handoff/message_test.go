package handoff

import (
	"reflect"
	"testing"

	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
)

func TestAMessageNamesTheTurnItSteered(t *testing.T) {
	tasks, body := &scripted{}, change("task.handoff.message")
	answers(t, call(t, methods(tasks), "task.handoff.message", "operation", body, nil), "ok",
		`{"taskId":"t-0123456789abcdef01234567","dispatchId":"dispatch","accepted":true,"receipt":{"state":"known","code":"","reference":{},"result":"","cancelRequested":false}}`)
	if !reflect.DeepEqual(tasks.asked, handoffsvc.SendMessageCommand{
		OperationID:    "operation",
		DeadlineMillis: body["deadlineMillis"],
		TaskID:         id24,
		DispatchID:     "dispatch",
		Message:        "go on",
	}) {
		t.Fatal(tasks.asked)
	}
}
