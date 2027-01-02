package handoff

import (
	"reflect"
	"testing"

	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
)

func TestACreateNamesItsTask(t *testing.T) {
	tasks, body := &scripted{}, change("task.handoff.create")
	answers(t, call(t, methods(tasks), "task.handoff.create", "operation", body, nil), "ok",
		`{"taskId":"t-0123456789abcdef01234567","accepted":true,"receipt":{"state":"known","code":"","reference":{},"result":"","cancelRequested":false}}`)
	if !reflect.DeepEqual(tasks.asked, handoffsvc.CreateHandoffCommand{
		OperationID:      "operation",
		DeadlineMillis:   body["deadlineMillis"],
		ProjectID:        "project",
		ExpectedRevision: head,
		Message:          "do the work",
	}) {
		t.Fatal(tasks.asked)
	}
}
