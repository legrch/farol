package delegation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestMessageSteersTheNamedDispatch(t *testing.T) {
	f, methods := started(t, task.Codex)
	answers(t, delegationTestCall(t, methods, "task.message", "steer", `{"dispatchId":"create","message":"adjust"}`), "ok",
		`{"operationId":"steer","taskId":"task","receipt":{"state":"known","code":"","reference":`+firstTurnJSON+`,"lifecycle":"running","result":"","cancelRequested":false}}`)
	if d := f.provider.dispatched; len(d) != 2 || d[1].Message != "adjust" || d[1].Intent.Action != task.Message {
		t.Fatal(d)
	}
}
