package delegation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestStatusLeavesTheTextOut(t *testing.T) {
	_, methods := followed(t, task.Codex)
	answers(t, delegationTestCall(t, methods, "task.status", "", `{"dispatchId":"create"}`), "ok",
		`{"taskId":"task","dispatchId":"create","reference":`+firstTurnJSON+`,"lifecycle":"completed","pending":false,"retained":true,"text":"","resultEvidence":"task_journal","delivery":"not_observed"}`)
}
