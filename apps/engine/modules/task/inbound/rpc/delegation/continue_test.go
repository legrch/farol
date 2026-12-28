package delegation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestContinueFollowsTheNamedDispatch(t *testing.T) {
	f, methods := followed(t, task.Codex)
	answers(t, delegationTestCall(t, methods, "task.continue", "follow", `{"dispatchId":"create","message":"second"}`), "ok",
		`{"operationId":"follow","taskId":"task","receipt":{"state":"known","code":"","reference":{"threadId":"thread","turnId":"turn-2"},"lifecycle":"running","result":"","cancelRequested":false}}`)
	if d := f.provider.dispatched; len(d) != 2 || d[1].Message != "second" || d[1].Intent.Action != task.Continue {
		t.Fatal(d)
	}
}
