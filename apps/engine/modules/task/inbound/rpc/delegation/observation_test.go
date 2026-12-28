package delegation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestObservationAnswersAnEmptyPageAsOne(t *testing.T) {
	_, methods := followed(t, task.Codex)
	answers(t, delegationTestCall(t, methods, "task.observation.read", "", `{"dispatchId":"create","limit":1,"includeResult":true}`), "ok",
		`{"taskId":"task","dispatchId":"create","reference":`+firstTurnJSON+`,"events":[],"next":{"streamId":"","generation":"0","sequence":"0"},"gap":false,"more":false,"sourceGap":false,"pending":false,"retained":true,"lifecycle":"completed","result":"result 1","resultEvidence":"task_journal","delivery":"not_observed"}`)
}
