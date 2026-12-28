package conversation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

func TestRemoveAnswersDoneRefusedOrUnknown(t *testing.T) {
	for _, row := range []struct {
		answer             repo.SavedConversationWrite
		status, code, data string
	}{
		{repo.SavedConversationWritten, "ok", "", `{"view":"new","continuity":"not_observed"}`},
		{repo.SavedConversationRefused, "refused", "CHATGPT_CONVERSATION_STATE_FAILED", ""},
		{repo.SavedConversationUnproven, "unknown", "CHATGPT_CONVERSATION_STATE_FAILED", ""},
	} {
		methods := savedMethods(t, &shelf{answer: row.answer})
		ask(t, methods, "recover", `{}`)
		if status, code, data := ask(t, methods, "remove", `{}`); status != row.status || code != row.code || data != row.data {
			t.Error(row.answer, status, code, data)
		}
	}
}
