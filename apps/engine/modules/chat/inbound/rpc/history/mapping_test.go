package history

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestBindingKeepsEveryFieldAndRendersCountersAsDecimals(t *testing.T) {
	s := &history{page: &handoff.HistoryListing{Offset: 32, Total: 40, Entries: []handoff.HistorySummary{
		{Key: domainhandoff.HistoryKey{BackendGeneration: "gen-one", OperationID: "op-one"}, Binding: bindingFixture("one"), ResultID: "result-one", ProviderConversationID: "conversation-one"},
		{Key: domainhandoff.HistoryKey{BackendGeneration: "gen-two", OperationID: "op-two"}, Binding: bindingFixture("two"), ResultID: "result-two", ProviderConversationID: "conversation-two"},
	}}}
	out := call(t, s, "list", `{"offset":32}`, "")
	const want = `{"offset":32,"total":40,"entries":[` +
		`{"key":{"backendGeneration":"gen-one","operationId":"op-one"},"binding":{"profileId":"profile-one","backendGeneration":"generation-one","ownerId":"owner-one","sessionId":"session-one","taskId":"task-one","taskEpoch":"9007199254740993","participantId":"participant-one","turnId":"turn-one","operationId":"operation-one","turnGeneration":"18446744073709551615"},"resultId":"result-one","conversationId":"conversation-one"},` +
		`{"key":{"backendGeneration":"gen-two","operationId":"op-two"},"binding":{"profileId":"profile-two","backendGeneration":"generation-two","ownerId":"owner-two","sessionId":"session-two","taskId":"task-two","taskEpoch":"9007199254740993","participantId":"participant-two","turnId":"turn-two","operationId":"operation-two","turnGeneration":"18446744073709551615"},"resultId":"result-two","conversationId":"conversation-two"}]}`
	if out.Status != "ok" || out.Code != "" || string(out.Data) != want || s.offset != 32 {
		t.Fatal("page not exact", string(out.Data), s.offset)
	}
}
