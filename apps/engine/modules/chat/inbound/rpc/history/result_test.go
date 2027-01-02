package history

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	historysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/history"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

const requestKey = `{"backendGeneration":"original","operationId":"operation"}`

const resultHead = `{"key":` + requestKey + `,"binding":{"profileId":"profile-result","backendGeneration":"generation-result","ownerId":"owner-result","sessionId":"session-result","taskId":"task-result","taskEpoch":"9007199254740993","participantId":"participant-result","turnId":"turn-result","operationId":"operation-result","turnGeneration":"18446744073709551615"},` +
	`"conversationId":"conversation","userTurnId":"user-turn","replyId":"reply","resultId":"result",` + evidenceHead

const evidenceHead = `"evidence":{"requested":{"provider":"farol-requested","alias":"alias-requested","accountId":"account-requested","modelId":"model-requested","effort":"effort-requested","mode":"mode-requested","connectorId":"connector-requested","connectorGrantId":"grant-requested","toolsEnabled":true},` +
	`"resolution":{"requestedAlias":"requested-alias","requestedExecutor":"requested-executor","requestedEffort":"requested-effort","requestedMode":"requested-mode","configSHA256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","translationId":"translation","resolved":{"provider":"farol-resolved","alias":"alias-resolved","accountId":"account-resolved","modelId":"model-resolved","effort":"effort-resolved","mode":"mode-resolved","connectorId":"connector-resolved","connectorGrantId":"grant-resolved","toolsEnabled":true}},` +
	`"resolutionSource":"configured",`

const resultTail = `"phase":"delivered","outcome":"completed","code":"CHAT_COMPLETED","text":"Retained answer ☀","complete":true,"acknowledged":true}`

func selectionFixture(tag string) selection.Selection {
	return selection.Selection{
		Provider:         "farol-" + tag,
		Alias:            "alias-" + tag,
		AccountID:        "account-" + tag,
		ModelID:          "model-" + tag,
		Effort:           "effort-" + tag,
		Mode:             "mode-" + tag,
		ToolsEnabled:     true,
		ConnectorID:      "connector-" + tag,
		ConnectorGrantID: "grant-" + tag,
	}
}

func factsFixture() selection.Facts {
	return selection.Facts{
		Model: selection.ControlFact{
			Source:  "public-control",
			Value:   "model-value",
			Literal: "Model literal",
		},
		Effort: selection.ControlFact{
			Source:  "",
			Value:   "effort-value",
			Literal: "Effort literal",
		},
		Mode: selection.ControlFact{Source: "unknown"},
		Connector: selection.ControlFact{
			Source:  "public-control",
			Value:   "connector-value",
			Literal: "Connector literal",
		},
		ObservedAtMillis: 9007199254740993,
	}
}

func resultFixture() *conversation.Result {
	return &conversation.Result{
		Binding:                bindingFixture("result"),
		ProviderConversationID: "conversation",
		ProviderUserTurnID:     "user-turn",
		ProviderReplyID:        "reply",
		ResultID:               "result",
		Evidence: selection.Evidence{
			Requested: selectionFixture("requested"),
			Resolution: selection.ModelResolution{
				RequestedAlias:    "requested-alias",
				RequestedExecutor: "requested-executor",
				RequestedEffort:   "requested-effort",
				RequestedMode:     "requested-mode",
				Resolved:          selectionFixture("resolved"),
				ConfigSHA256:      strings.Repeat("a", 64),
				TranslationID:     "translation",
			},
			ResolutionSource:  "configured",
			Admitted:          selectionFixture("admitted"),
			AdmissionSource:   "owner-approved",
			Observed:          factsFixture(),
			PinnedSource:      "pinned",
			ObservationSource: "public-control",
			EvidenceID:        "evidence",
		},
		Phase:        "delivered",
		Outcome:      "completed",
		Code:         "CHAT_COMPLETED",
		Text:         "Retained answer ☀",
		Complete:     true,
		Acknowledged: true,
	}
}

func TestResultRejectsEffectsAndRequestSelectedAuthority(t *testing.T) {
	for _, tc := range []struct {
		name      string
		body      string
		operation string
	}{
		{"extra authority field", `{"backendGeneration":"old","operationId":"op","profileId":"other"}`, ""},
		{"effect", `{"backendGeneration":"old","operationId":"op"}`, "effect"},
		{"missing operation", `{"backendGeneration":"old"}`, ""},
		{"duplicate key", `{"backendGeneration":"old","backendGeneration":"new","operationId":"op"}`, ""},
		{"empty body", ``, ""},
	} {
		s := &transcript{}
		out := call(t, s, "result", tc.body, tc.operation)
		if out.Status != "refused" || out.Code != "invalid_ingress_request" || len(out.Data) != 0 || s.calls != 0 {
			t.Fatal("invalid request reached history", tc.name, out, s.calls)
		}
	}
}

func TestEvidenceOmitsAdmittedAndObservedWhenTheirSourceIsUnknown(t *testing.T) {
	admitted := `"admitted":{"provider":"farol-admitted","alias":"alias-admitted","accountId":"account-admitted","modelId":"model-admitted","effort":"effort-admitted","mode":"mode-admitted","connectorId":"connector-admitted","connectorGrantId":"grant-admitted","toolsEnabled":true},`
	observed := `"observed":{"model":{"source":"public-control","value":"model-value","literal":"Model literal"},"effort":{"source":"unknown","value":"effort-value","literal":"Effort literal"},"mode":{"source":"unknown","value":"","literal":""},"connector":{"source":"public-control","value":"connector-value","literal":"Connector literal"},"observedAtMillis":"9007199254740993"},`
	tail := `"observationSource":"public-control","evidenceId":"evidence","pinnedSource":"pinned"},` + resultTail
	for _, tc := range []struct {
		name   string
		mutate func(*conversation.Result)
		want   string
	}{
		{"admitted and observed present", func(*conversation.Result) {}, resultHead + admitted + `"admissionSource":"owner-approved",` + observed + tail},
		{"admission unknown drops admitted", func(r *conversation.Result) { r.Evidence.AdmissionSource = "unknown" },
			resultHead + `"admissionSource":"unknown",` + observed + tail},
		{"observation unknown drops observed", func(r *conversation.Result) { r.Evidence.ObservationSource = "unknown" },
			resultHead + admitted + `"admissionSource":"owner-approved","observationSource":"unknown","evidenceId":"evidence","pinnedSource":"pinned"},` + resultTail},
		{"both unknown", func(r *conversation.Result) {
			r.Evidence.AdmissionSource, r.Evidence.ObservationSource = "unknown", "unknown"
		}, resultHead + `"admissionSource":"unknown","observationSource":"unknown","evidenceId":"evidence","pinnedSource":"pinned"},` + resultTail},
	} {
		result := resultFixture()
		tc.mutate(result)
		s := &transcript{result: result}
		out := call(t, s, "result", requestKey, "")
		if out.Status != "ok" || out.Code != "" || string(out.Data) != tc.want || s.calls != 1 {
			t.Fatal("result not exact", tc.name, string(out.Data))
		}
	}
}

func TestResultEchoesTheRequestedKeyAndIsExactWhenIncomplete(t *testing.T) {
	result := resultFixture()
	result.Phase, result.Outcome, result.Code, result.Text, result.Complete, result.Acknowledged = "streaming", "unknown", "CHAT_PENDING", "", false, false
	result.Evidence.AdmissionSource, result.Evidence.ObservationSource = "unknown", "unknown"
	s := &transcript{result: result}
	out := call(t, s, "result", requestKey, "")
	want := resultHead + `"admissionSource":"unknown","observationSource":"unknown","evidenceId":"evidence","pinnedSource":"pinned"},"phase":"streaming","outcome":"unknown","code":"CHAT_PENDING","text":"","complete":false,"acknowledged":false}`
	if out.Status != "ok" || out.Code != "" || string(out.Data) != want || s.calls != 1 || s.key != (historysvc.ReadAnswerQuery{
		BackendGeneration: "original",
		OperationID:       "operation",
	}) {
		t.Fatal("result not exact", string(out.Data), s.key)
	}
}

func TestResultReplacesBytesOfTheStoredTextThatAreNotText(t *testing.T) {
	result := resultFixture()
	result.Text = "a\xffb"
	out := call(t, &transcript{result: result}, "result", requestKey, "")
	if out.Status != "ok" || !strings.Contains(string(out.Data), "\"text\":\"a\uFFFDb\"") {
		t.Fatal(out.Status, string(out.Data))
	}
}

func TestResultTooLargeForItsWireShapeIsAnErrorNotData(t *testing.T) {
	result := resultFixture()
	result.Text = strings.Repeat("x", 8193)
	out, err := served(t, &transcript{result: result})["chat.history.result"].Handle(context.Background(), envelope.Request{Body: json.RawMessage(requestKey)})
	if !errors.Is(err, invocation.ErrAnswer) || out != nil {
		t.Fatal("oversized result became data", out, err)
	}
}
