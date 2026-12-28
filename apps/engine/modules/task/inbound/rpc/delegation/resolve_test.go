package delegation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestResolveAnswersTheBindingOfTheTurn(t *testing.T) {
	methods := routed(t, delegationTestNew(t, delegationTestSetup(t, task.Codex).selected(t, 1)))
	answers(t, delegationTestCall(t, methods, "task.resolve", "", "{}"), "ok",
		`{"binding":`+bindingJSON+`,"capabilities":{"create":true,"continue":true,"resume":true,"message":true,"cancel":false}}`)
}
