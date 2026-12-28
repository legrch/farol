package delegation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCreateStartsTheTaskOnceUnderItsOperation(t *testing.T) {
	f := delegationTestSetup(t, task.Codex)
	methods := routed(t, delegationTestNew(t, f.selected(t, 1)))
	want := `{"operationId":"create","taskId":"task","receipt":{"state":"known","code":"","reference":` + firstTurnJSON + `,"lifecycle":"running","result":"","cancelRequested":false}}`
	for range 2 {
		answers(t, delegationTestCall(t, methods, "task.create", "create", `{"message":"first"}`), "ok", want)
	}
	if d := f.provider.dispatched; len(d) != 1 || d[0].Message != "first" || d[0].Intent.Action != task.Create {
		t.Fatal(d)
	}
}
