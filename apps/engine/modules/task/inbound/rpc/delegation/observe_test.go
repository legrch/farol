package delegation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestObserveAnswersWhereTheTaskStands(t *testing.T) {
	f, methods := started(t, task.Codex)
	answers(t, delegationTestCall(t, methods, "task.observe", "", "{}"), "ok",
		`{"taskId":"task","binding":`+bindingJSON+`,"parentThreadId":"parent","parentTurnId":"parent-turn","reference":`+firstTurnJSON+`,"lifecycle":"completed","dispatchId":"create","cancelRequested":false}`)
	if len(f.provider.dispatched) != 1 {
		t.Fatal("a read became a dispatch", f.provider.dispatched)
	}
}
