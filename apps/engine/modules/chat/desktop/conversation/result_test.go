package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	conversationct "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	"github.com/legrch/farol/transport/desktop"
)

const requestKey = `{"backendGeneration":"original","operationId":"operation"}`

func TestResultRejectsEffectsAndRequestSelectedAuthority(t *testing.T) {
	for _, tc := range []struct{ name, body, operation string }{
		{"extra authority field", `{"backendGeneration":"old","operationId":"op","profileId":"other"}`, ""},
		{"effect", `{"backendGeneration":"old","operationId":"op"}`, "effect"},
		{"missing operation", `{"backendGeneration":"old"}`, ""},
		{"duplicate key", `{"backendGeneration":"old","backendGeneration":"new","operationId":"op"}`, ""},
		{"empty body", ``, ""},
	} {
		s := &history{}
		out := call(t, s, "result", tc.body, tc.operation)
		if out.Status != "refused" || out.Code != "invalid_ingress_request" || len(out.Data) != 0 || s.calls != 0 {
			t.Fatal("invalid request reached history", tc.name, out, s.calls)
		}
	}
}

func TestResultEchoesTheRequestedKeyAndIsExactWhenIncomplete(t *testing.T) {
	result := resultFixture()
	result.Phase, result.Outcome, result.Code, result.Text, result.Complete, result.Acknowledged = "streaming", "unknown", "CHAT_PENDING", "", false, false
	result.Evidence.AdmissionSource, result.Evidence.ObservationSource = "unknown", "unknown"
	s := &history{result: result}
	out := call(t, s, "result", requestKey, "")
	want := resultHead + `"admissionSource":"unknown","observationSource":"unknown","evidenceId":"evidence","pinnedSource":"pinned"},"phase":"streaming","outcome":"unknown","code":"CHAT_PENDING","text":"","complete":false,"acknowledged":false}`
	if out.Status != "ok" || out.Code != "" || string(out.Data) != want || s.calls != 1 || s.key != (conversationct.HistoryKey{BackendGeneration: "original", OperationID: "operation"}) {
		t.Fatal("result not exact", string(out.Data), s.key)
	}
}

func TestResultTooLargeForItsWireShapeIsAnErrorNotData(t *testing.T) {
	result := resultFixture()
	result.Text = strings.Repeat("x", 8193)
	out, err := Methods(&history{result: result})["chat.history.result"].Handle(context.Background(), desktop.Request{Body: json.RawMessage(requestKey)})
	if err == nil || err.Error() != "desktop_result_invalid" || out != nil {
		t.Fatal("oversized result became data", out, err)
	}
}
