package handoff

import (
	"reflect"
	"testing"

	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
)

func TestAStopTellsItsThreeFacts(t *testing.T) {
	tasks, body := &scripted{}, change("task.handoff.stop")
	answers(t, call(t, methods(tasks), "task.handoff.stop", "operation", body, nil), "ok",
		`{"taskId":"t-0123456789abcdef01234567","receipt":{"state":"known","code":"","reference":{},"result":"","cancelRequested":false},"requested":true,"ended":false}`)
	if !reflect.DeepEqual(tasks.asked, handoffsvc.StopHandoffCommand{
		OperationID:    "operation",
		DeadlineMillis: body["deadlineMillis"],
		TaskID:         id24,
		DispatchID:     "dispatch",
	}) {
		t.Fatal(tasks.asked)
	}
}
