package conversation

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	conversationct "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/transport/desktop"
)

// history is a consumer-side double: it records what reached the facade and
// answers with the configured page, result or error. The real facade, its
// authority and its retained records are exercised on the native graph in
// tests/engine/history_test.go.
type history struct {
	calls  int
	offset uint32
	key    conversationct.HistoryKey
	page   *conversationct.HistoryPage
	result *conversationct.Result
	err    error
}

func (s *history) List(_ context.Context, offset uint32) (*conversationct.HistoryPage, error) {
	s.calls++
	s.offset = offset
	if s.err != nil {
		return nil, s.err
	}
	if s.page != nil {
		return s.page, nil
	}
	return &conversationct.HistoryPage{Entries: []conversationct.HistorySummary{}}, nil
}
func (s *history) Read(_ context.Context, key conversationct.HistoryKey) (*conversationct.Result, error) {
	s.calls++
	s.key = key
	if s.err != nil {
		return nil, s.err
	}
	if s.result != nil {
		return s.result, nil
	}
	return nil, &conversationct.Failure{Code: "CHAT_HANDOFF_REFUSED", Source: "chat-history", Retry: "never"}
}

// call reaches a handler only through the production registry.
func call(t *testing.T, s *history, method, body, operation string) *desktop.Outcome {
	t.Helper()
	out, err := Methods(s)["chat.history."+method].Handle(context.Background(), desktop.Request{Body: json.RawMessage(body), OperationID: operation})
	if err != nil || out == nil {
		t.Fatal("history method failed", method, body, err)
	}
	return out
}

func bindingFixture(tag string) conversationct.Binding {
	return conversationct.Binding{ProfileID: "profile-" + tag, BackendGeneration: "generation-" + tag, OwnerID: "owner-" + tag, SessionID: "session-" + tag, TaskID: "task-" + tag, TaskEpoch: 9007199254740993, ParticipantID: "participant-" + tag, TurnID: "turn-" + tag, OperationID: "operation-" + tag, TurnGeneration: 18446744073709551615}
}

func selectionFixture(tag string) conversationct.Selection {
	return conversationct.Selection{Provider: "farol-" + tag, Alias: "alias-" + tag, AccountID: "account-" + tag, ModelID: "model-" + tag, Effort: "effort-" + tag, Mode: "mode-" + tag, ToolsEnabled: true, ConnectorID: "connector-" + tag, ConnectorGrantID: "grant-" + tag}
}

func factsFixture() conversationct.SelectionFacts {
	return conversationct.SelectionFacts{
		Model:            conversationct.ControlFact{Source: "public-control", Value: "model-value", Literal: "Model literal"},
		Effort:           conversationct.ControlFact{Source: "", Value: "effort-value", Literal: "Effort literal"},
		Mode:             conversationct.ControlFact{Source: "unknown"},
		Connector:        conversationct.ControlFact{Source: "public-control", Value: "connector-value", Literal: "Connector literal"},
		ObservedAtMillis: 9007199254740993,
	}
}

func resultFixture() *conversationct.Result {
	return &conversationct.Result{
		Binding: bindingFixture("result"), ConversationID: "conversation", UserTurnID: "user-turn", ReplyID: "reply", ResultID: "result",
		Evidence: conversationct.SelectionEvidence{
			Requested: selectionFixture("requested"),
			Resolution: conversationct.ModelResolution{RequestedAlias: "requested-alias", RequestedExecutor: "requested-executor", RequestedEffort: "requested-effort", RequestedMode: "requested-mode",
				Resolved: selectionFixture("resolved"), ConfigSHA256: strings.Repeat("a", 64), TranslationID: "translation"},
			ResolutionSource: "configured", Admitted: selectionFixture("admitted"), AdmissionSource: "owner-approved",
			Observed: factsFixture(), PinnedSource: "pinned", ObservationSource: "public-control", EvidenceID: "evidence",
		},
		Phase: "delivered", Outcome: "completed", Code: "CHAT_COMPLETED", Text: "Retained answer ☀", Complete: true, Acknowledged: true,
	}
}

func TestMethodSetIsExactlyTheTwoReads(t *testing.T) {
	methods := Methods(&history{})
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
