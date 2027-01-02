package history

import (
	"testing"

	historysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/history"
)

func TestBindingKeepsEveryFieldAndRendersCountersAsDecimals(t *testing.T) {
	s := &transcript{page: &historysvc.ListAnswersResult{
		Offset: 32,
		Total:  40,
		Entries: []historysvc.Entry{
			{Binding: bindingFixture("one"), ResultID: "result-one", ProviderConversationID: "conversation-one"},
			{Binding: bindingFixture("two"), ResultID: "result-two", ProviderConversationID: "conversation-two"},
		},
	}}
	out := call(t, s, "list", `{"offset":32}`, "")
	const want = `{"offset":32,"total":40,"entries":[` +
		`{"key":{"backendGeneration":"generation-one","operationId":"operation-one"},"binding":{"profileId":"profile-one","backendGeneration":"generation-one","ownerId":"owner-one","sessionId":"session-one","taskId":"task-one","taskEpoch":"9007199254740993","participantId":"participant-one","turnId":"turn-one","operationId":"operation-one","turnGeneration":"18446744073709551615"},"resultId":"result-one","conversationId":"conversation-one"},` +
		`{"key":{"backendGeneration":"generation-two","operationId":"operation-two"},"binding":{"profileId":"profile-two","backendGeneration":"generation-two","ownerId":"owner-two","sessionId":"session-two","taskId":"task-two","taskEpoch":"9007199254740993","participantId":"participant-two","turnId":"turn-two","operationId":"operation-two","turnGeneration":"18446744073709551615"},"resultId":"result-two","conversationId":"conversation-two"}]}`
	if out.Status != "ok" || out.Code != "" || string(out.Data) != want || s.offset != 32 {
		t.Fatal("page not exact", string(out.Data), s.offset)
	}
}
