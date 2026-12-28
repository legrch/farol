package delegation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestOperationAnswersWhatIsKeptOfIt(t *testing.T) {
	_, methods := started(t, task.Codex)
	answers(t, delegationTestCall(t, methods, "task.operation.status", "", `{"operationId":"create"}`), "ok",
		`{"operationId":"create","taskId":"task","action":"create","lineage":`+firstTurnJSON+`,"receipt":{"state":"known","code":"","reference":`+firstTurnJSON+`,"lifecycle":"running","result":"","cancelRequested":false}}`)
}
