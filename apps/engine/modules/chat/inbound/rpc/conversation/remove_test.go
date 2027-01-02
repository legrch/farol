package conversation

import (
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

func TestRemoveAnswersDoneRefusedOrUnknown(t *testing.T) {
	for _, row := range []struct {
		answer repoport.SavedConversationWrite
		status string
		code   string
		data   string
	}{
		{repoport.SavedConversationWritten, "ok", "", `{"view":"new","continuity":"not_observed"}`},
		{repoport.SavedConversationRefused, "refused", "CHATGPT_CONVERSATION_STATE_FAILED", ""},
		{repoport.SavedConversationUnproven, "unknown", "CHATGPT_CONVERSATION_STATE_FAILED", ""},
	} {
		methods := savedMethods(t, &shelf{answer: row.answer})
		ask(t, methods, "recover", `{}`)
		if status, code, data := ask(t, methods, "remove", `{}`); status != row.status || code != row.code || data != row.data {
			t.Error(row.answer, status, code, data)
		}
	}
}

func TestRemoveRefusalCodesReachTheDesktop(t *testing.T) {
	for _, row := range []struct {
		pending bool
		review  bool
		want    string
	}{
		{true, true, "CHATGPT_TASK_PREVIEW_PENDING"},
		{false, true, "CHATGPT_TASK_REQUIRES_REVIEW"},
	} {
		records := &shelf{
			answer:  repoport.SavedConversationWritten,
			pending: row.pending,
			review:  row.review,
		}
		methods := savedMethods(t, records)
		ask(t, methods, "recover", "{}")
		before := records.reached
		status, code, data := ask(t, methods, "remove", "{}")
		if status != "refused" || code != row.want || data != "" || records.reached != before {
			t.Error(status, code, data, records.reached)
		}
	}
}
