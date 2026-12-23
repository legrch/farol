package conversation

import (
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
)

func TestRetainAnswersDoneRefusedOrUnknown(t *testing.T) {
	body := `{"operationId":"` + savedOperation + `","outcome":"completed","routed":true,"address":"` + savedAddress + `"}`
	for _, row := range []struct {
		answer             repo.SavedConversationWrite
		status, code, data string
	}{
		{repo.SavedConversationWritten, "ok", "", `{"state":"retained","continuity":"retained"}`},
		{repo.SavedConversationRefused, "refused", "CHATGPT_CONVERSATION_STATE_FAILED", ""},
		{repo.SavedConversationUnproven, "unknown", "CHATGPT_CONVERSATION_STATE_FAILED", ""},
	} {
		methods := savedMethods(t, &shelf{answer: row.answer})
		ask(t, methods, "recover", `{}`)
		if status, code, data := ask(t, methods, "retain", body); status != row.status || code != row.code || data != row.data {
			t.Error(row.answer, status, code, data)
		}
	}
	// A task that sent nothing is done and changes nothing.
	methods := savedMethods(t, &shelf{answer: repo.SavedConversationUnproven})
	ask(t, methods, "recover", `{}`)
	unsent := `{"operationId":"` + savedOperation + `","outcome":"failed_before_submit","routed":true}`
	if status, _, data := ask(t, methods, "retain", unsent); status != "ok" || data != `{"state":"new","continuity":"not_observed"}` {
		t.Error(status, data)
	}
	if status, _, _ := ask(t, methods, "retain", `{"operationId":"`+savedOperation+`","outcome":"send_requested","routed":true}`); status != "refused" {
		t.Error(status)
	}
}
