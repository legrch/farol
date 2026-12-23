package task

import (
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestTheOneQuestionAnswersBoth(t *testing.T) {
	h := started(t, private(t))
	h.prepared(one)
	var answer wire.ChatTaskVerdict
	h.ok("chat.task.current", `{"kind":"attachment","operationId":"`+one+`","facts":`+facts+`}`, "ChatTaskVerdict", &answer)
	if answer.Refusal != nil || answer.Code != nil || !answer.Stands || !answer.Confirmable || answer.Drop {
		t.Fatal(answer)
	}
	answer = wire.ChatTaskVerdict{}
	h.ok("chat.task.current", `{"kind":"readonly","workspaceId":"w","shownId":"`+one+`","facts":{"buildId":"build"}}`, "ChatTaskVerdict", &answer)
	if answer.Refusal == nil || *answer.Refusal != "CHATGPT_TASK_PREVIEW_PENDING" || answer.Code != nil {
		t.Fatal(answer)
	}
}
