package delegation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestResumeTakesUpTheNamedDispatch(t *testing.T) {
	f, methods := followed(t, task.Claude)
	answers(t, delegationTestCall(t, methods, "task.resume", "again", `{"dispatchId":"create","message":"second"}`), "ok",
		`{"operationId":"again","taskId":"task","receipt":{"state":"known","code":"","reference":{"sessionId":"session","invocationId":"again"},"lifecycle":"running","result":"","cancelRequested":false}}`)
	if d := f.provider.dispatched; len(d) != 2 || d[1].Message != "second" || d[1].Intent.Action != task.Resume {
		t.Fatal(d)
	}
}
