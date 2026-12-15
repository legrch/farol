package boot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/transport/desktop"
)

// historyIngressFixture is a consumer-side double: it records what reached the
// history facade and answers with the configured page, result or error.
type historyIngressFixture struct {
	calls  int
	offset uint32
	key    conversation.HistoryKey
	page   *conversation.HistoryPage
	result *conversation.Result
	err    error
}

func (s *historyIngressFixture) List(_ context.Context, offset uint32) (*conversation.HistoryPage, error) {
	s.calls++
	s.offset = offset
	if s.err != nil {
		return nil, s.err
	}
	if s.page != nil {
		return s.page, nil
	}
	return &conversation.HistoryPage{Entries: []conversation.HistorySummary{}}, nil
}
func (s *historyIngressFixture) Read(_ context.Context, key conversation.HistoryKey) (*conversation.Result, error) {
	s.calls++
	s.key = key
	if s.err != nil {
		return nil, s.err
	}
	if s.result != nil {
		return s.result, nil
	}
	return nil, &conversation.Failure{Code: "CHAT_HANDOFF_REFUSED", Source: "chat-history", Retry: "never"}
}

func historyCall(t *testing.T, s *historyIngressFixture, method, body, operation string) *desktop.Outcome {
	t.Helper()
	out, err := chatHistoryMethods(s)["chat.history."+method].Handle(context.Background(), desktop.Request{Body: json.RawMessage(body), OperationID: operation})
	if err != nil || out == nil {
		t.Fatal("history method failed", method, body, err)
	}
	return out
}

func historyBinding(tag string) conversation.Binding {
	return conversation.Binding{ProfileID: "profile-" + tag, BackendGeneration: "generation-" + tag, OwnerID: "owner-" + tag, SessionID: "session-" + tag, TaskID: "task-" + tag, TaskEpoch: 9007199254740993, ParticipantID: "participant-" + tag, TurnID: "turn-" + tag, OperationID: "operation-" + tag, TurnGeneration: 18446744073709551615}
}

func historySelection(tag string) conversation.Selection {
	return conversation.Selection{Provider: "farol-" + tag, Alias: "alias-" + tag, AccountID: "account-" + tag, ModelID: "model-" + tag, Effort: "effort-" + tag, Mode: "mode-" + tag, ToolsEnabled: true, ConnectorID: "connector-" + tag, ConnectorGrantID: "grant-" + tag}
}

func historyFacts() conversation.SelectionFacts {
	return conversation.SelectionFacts{
		Model:            conversation.ControlFact{Source: "public-control", Value: "model-value", Literal: "Model literal"},
		Effort:           conversation.ControlFact{Source: "", Value: "effort-value", Literal: "Effort literal"},
		Mode:             conversation.ControlFact{Source: "unknown"},
		Connector:        conversation.ControlFact{Source: "public-control", Value: "connector-value", Literal: "Connector literal"},
		ObservedAtMillis: 9007199254740993,
	}
}

func historyResult() *conversation.Result {
	return &conversation.Result{
		Binding: historyBinding("result"), ConversationID: "conversation", UserTurnID: "user-turn", ReplyID: "reply", ResultID: "result",
		Evidence: conversation.SelectionEvidence{
			Requested: historySelection("requested"),
			Resolution: conversation.ModelResolution{RequestedAlias: "requested-alias", RequestedExecutor: "requested-executor", RequestedEffort: "requested-effort", RequestedMode: "requested-mode",
				Resolved: historySelection("resolved"), ConfigSHA256: strings.Repeat("a", 64), TranslationID: "translation"},
			ResolutionSource: "configured", Admitted: historySelection("admitted"), AdmissionSource: "owner-approved",
			Observed: historyFacts(), PinnedSource: "pinned", ObservationSource: "public-control", EvidenceID: "evidence",
		},
		Phase: "delivered", Outcome: "completed", Code: "CHAT_COMPLETED", Text: "Retained answer ☀", Complete: true, Acknowledged: true,
	}
}

const historyRequestKey = `{"backendGeneration":"original","operationId":"operation"}`

func TestHistoryIngressRejectsEffectsAndRequestSelectedAuthority(t *testing.T) {
	for _, tc := range []struct{ name, method, body, operation string }{
		{"list effect", "list", `{"offset":0}`, "effect"},
		{"list offset above the bound", "list", `{"offset":1025}`, ""},
		{"list negative offset", "list", `{"offset":-1}`, ""},
		{"list extra authority field", "list", `{"offset":0,"ownerId":"other"}`, ""},
		{"list duplicate key", "list", `{"offset":0,"offset":1}`, ""},
		{"list trailing value", "list", `{"offset":0} {"offset":1}`, ""},
		{"list empty body", "list", ``, ""},
		{"list missing offset", "list", `{}`, ""},
		{"list not an object", "list", `[]`, ""},
		{"result extra authority field", "result", `{"backendGeneration":"old","operationId":"op","profileId":"other"}`, ""},
		{"result effect", "result", `{"backendGeneration":"old","operationId":"op"}`, "effect"},
		{"result missing operation", "result", `{"backendGeneration":"old"}`, ""},
		{"result duplicate key", "result", `{"backendGeneration":"old","backendGeneration":"new","operationId":"op"}`, ""},
		{"result empty body", "result", ``, ""},
	} {
		s := &historyIngressFixture{}
		out := historyCall(t, s, tc.method, tc.body, tc.operation)
		if out.Status != "refused" || out.Code != "invalid_ingress_request" || len(out.Data) != 0 || s.calls != 0 {
			t.Fatal("invalid request reached history", tc.name, out, s.calls)
		}
	}
}

func TestHistoryListOutcomeIsExact(t *testing.T) {
	s := &historyIngressFixture{}
	out := historyCall(t, s, "list", `{"offset":0}`, "")
	if out.Status != "ok" || out.Code != "" || string(out.Data) != `{"offset":0,"total":0,"entries":[]}` || s.calls != 1 || s.offset != 0 {
		t.Fatal("empty history not exact", out, s.calls)
	}
	s = &historyIngressFixture{page: &conversation.HistoryPage{Offset: 32, Total: 40, Entries: []conversation.HistorySummary{
		{Key: conversation.HistoryKey{BackendGeneration: "gen-one", OperationID: "op-one"}, Binding: historyBinding("one"), ResultID: "result-one", ConversationID: "conversation-one"},
		{Key: conversation.HistoryKey{BackendGeneration: "gen-two", OperationID: "op-two"}, Binding: historyBinding("two"), ResultID: "result-two", ConversationID: "conversation-two"},
	}}}
	out = historyCall(t, s, "list", `{"offset":32}`, "")
	const want = `{"offset":32,"total":40,"entries":[` +
		`{"key":{"backendGeneration":"gen-one","operationId":"op-one"},"binding":{"profileId":"profile-one","backendGeneration":"generation-one","ownerId":"owner-one","sessionId":"session-one","taskId":"task-one","taskEpoch":"9007199254740993","participantId":"participant-one","turnId":"turn-one","operationId":"operation-one","turnGeneration":"18446744073709551615"},"resultId":"result-one","conversationId":"conversation-one"},` +
		`{"key":{"backendGeneration":"gen-two","operationId":"op-two"},"binding":{"profileId":"profile-two","backendGeneration":"generation-two","ownerId":"owner-two","sessionId":"session-two","taskId":"task-two","taskEpoch":"9007199254740993","participantId":"participant-two","turnId":"turn-two","operationId":"operation-two","turnGeneration":"18446744073709551615"},"resultId":"result-two","conversationId":"conversation-two"}]}`
	if out.Status != "ok" || out.Code != "" || string(out.Data) != want || s.offset != 32 {
		t.Fatal("page not exact", string(out.Data), s.offset)
	}
}

const historyEvidenceHead = `"evidence":{"requested":{"provider":"farol-requested","alias":"alias-requested","accountId":"account-requested","modelId":"model-requested","effort":"effort-requested","mode":"mode-requested","connectorId":"connector-requested","connectorGrantId":"grant-requested","toolsEnabled":true},` +
	`"resolution":{"requestedAlias":"requested-alias","requestedExecutor":"requested-executor","requestedEffort":"requested-effort","requestedMode":"requested-mode","configSHA256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","translationId":"translation","resolved":{"provider":"farol-resolved","alias":"alias-resolved","accountId":"account-resolved","modelId":"model-resolved","effort":"effort-resolved","mode":"mode-resolved","connectorId":"connector-resolved","connectorGrantId":"grant-resolved","toolsEnabled":true}},` +
	`"resolutionSource":"configured",`

const historyResultHead = `{"key":` + historyRequestKey + `,"binding":{"profileId":"profile-result","backendGeneration":"generation-result","ownerId":"owner-result","sessionId":"session-result","taskId":"task-result","taskEpoch":"9007199254740993","participantId":"participant-result","turnId":"turn-result","operationId":"operation-result","turnGeneration":"18446744073709551615"},` +
	`"conversationId":"conversation","userTurnId":"user-turn","replyId":"reply","resultId":"result",` + historyEvidenceHead

const historyResultTail = `"phase":"delivered","outcome":"completed","code":"CHAT_COMPLETED","text":"Retained answer ☀","complete":true,"acknowledged":true}`

func TestHistoryResultOutcomeIsExact(t *testing.T) {
	admitted := `"admitted":{"provider":"farol-admitted","alias":"alias-admitted","accountId":"account-admitted","modelId":"model-admitted","effort":"effort-admitted","mode":"mode-admitted","connectorId":"connector-admitted","connectorGrantId":"grant-admitted","toolsEnabled":true},`
	observed := `"observed":{"model":{"source":"public-control","value":"model-value","literal":"Model literal"},"effort":{"source":"unknown","value":"effort-value","literal":"Effort literal"},"mode":{"source":"unknown","value":"","literal":""},"connector":{"source":"public-control","value":"connector-value","literal":"Connector literal"},"observedAtMillis":"9007199254740993"},`
	tail := `"observationSource":"public-control","evidenceId":"evidence","pinnedSource":"pinned"},` + historyResultTail
	for _, tc := range []struct {
		name   string
		mutate func(*conversation.Result)
		want   string
	}{
		{"admitted and observed present", func(*conversation.Result) {}, historyResultHead + admitted + `"admissionSource":"owner-approved",` + observed + tail},
		{"admission unknown drops admitted", func(r *conversation.Result) { r.Evidence.AdmissionSource = "unknown" },
			historyResultHead + `"admissionSource":"unknown",` + observed + tail},
		{"observation unknown drops observed", func(r *conversation.Result) { r.Evidence.ObservationSource = "unknown" },
			historyResultHead + admitted + `"admissionSource":"owner-approved",` + `"observationSource":"unknown","evidenceId":"evidence","pinnedSource":"pinned"},` + historyResultTail},
		{"both unknown", func(r *conversation.Result) {
			r.Evidence.AdmissionSource, r.Evidence.ObservationSource = "unknown", "unknown"
		}, historyResultHead + `"admissionSource":"unknown","observationSource":"unknown","evidenceId":"evidence","pinnedSource":"pinned"},` + historyResultTail},
		{"incomplete unacknowledged result", func(r *conversation.Result) {
			r.Phase, r.Outcome, r.Code, r.Text, r.Complete, r.Acknowledged = "streaming", "unknown", "CHAT_PENDING", "", false, false
			r.Evidence.AdmissionSource, r.Evidence.ObservationSource = "unknown", "unknown"
		}, historyResultHead + `"admissionSource":"unknown","observationSource":"unknown","evidenceId":"evidence","pinnedSource":"pinned"},"phase":"streaming","outcome":"unknown","code":"CHAT_PENDING","text":"","complete":false,"acknowledged":false}`},
	} {
		result := historyResult()
		tc.mutate(result)
		s := &historyIngressFixture{result: result}
		out := historyCall(t, s, "result", historyRequestKey, "")
		if out.Status != "ok" || out.Code != "" || string(out.Data) != tc.want || s.calls != 1 || s.key != (conversation.HistoryKey{BackendGeneration: "original", OperationID: "operation"}) {
			t.Fatal("result not exact", tc.name, string(out.Data), s.key)
		}
	}
}

func TestHistoryResultTooLargeForItsWireShapeIsAnErrorNotData(t *testing.T) {
	result := historyResult()
	result.Text = strings.Repeat("x", 8193)
	out, err := chatHistoryMethods(&historyIngressFixture{result: result})["chat.history.result"].Handle(context.Background(), desktop.Request{Body: json.RawMessage(historyRequestKey)})
	if err == nil || err.Error() != "desktop_result_invalid" || out != nil {
		t.Fatal("oversized result became data", out, err)
	}
}

func TestHistoryFailureOutcomes(t *testing.T) {
	failure := func(code string) error {
		return &conversation.Failure{Code: code, Source: "chat-history", Retry: "never"}
	}
	for _, tc := range []struct {
		name   string
		err    error
		status string
		code   string
	}{
		{"handoff invalid", failure("CHAT_HANDOFF_INVALID"), "refused", "CHAT_HANDOFF_INVALID"},
		{"handoff refused", failure("CHAT_HANDOFF_REFUSED"), "refused", "CHAT_HANDOFF_REFUSED"},
		{"wrapped refusal", fmt.Errorf("wrapped: %w", failure("CHAT_HANDOFF_REFUSED")), "refused", "CHAT_HANDOFF_REFUSED"},
		{"other classified failure", failure("CHAT_HANDOFF_UNAVAILABLE"), "unknown", "CHAT_HANDOFF_UNAVAILABLE"},
		{"history unavailable failure", failure("CHAT_HISTORY_UNAVAILABLE"), "unknown", "CHAT_HISTORY_UNAVAILABLE"},
		{"wrapped other failure", fmt.Errorf("wrapped: %w", failure("CHAT_HANDOFF_STALE")), "unknown", "CHAT_HANDOFF_STALE"},
		{"unclassified error", errors.New("disk on fire"), "unknown", "CHAT_HISTORY_UNAVAILABLE"},
	} {
		for method, body := range map[string]string{"list": `{"offset":0}`, "result": historyRequestKey} {
			s := &historyIngressFixture{err: tc.err}
			out := historyCall(t, s, method, body, "")
			if out.Status != tc.status || out.Code != tc.code || len(out.Data) != 0 || s.calls != 1 {
				t.Fatal("failure mapping changed", tc.name, method, out)
			}
		}
	}
}

func TestHistoryMethodSetIsExactlyTheTwoReads(t *testing.T) {
	methods := chatHistoryMethods(&historyIngressFixture{})
	names := make([]string, 0, len(methods))
	for name, method := range methods {
		names = append(names, name)
		if method.Concurrent || method.Handle == nil {
			t.Fatal("history method shape changed", name)
		}
	}
	sort.Strings(names)
	if !reflect.DeepEqual(names, []string{"chat.history.list", "chat.history.result"}) {
		t.Fatal("history method set changed", names)
	}
}
