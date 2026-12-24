package conversation

import (
	"testing"

	conversationct "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
)

const resultHead = `{"key":` + requestKey + `,"binding":{"profileId":"profile-result","backendGeneration":"generation-result","ownerId":"owner-result","sessionId":"session-result","taskId":"task-result","taskEpoch":"9007199254740993","participantId":"participant-result","turnId":"turn-result","operationId":"operation-result","turnGeneration":"18446744073709551615"},` +
	`"conversationId":"conversation","userTurnId":"user-turn","replyId":"reply","resultId":"result",` + evidenceHead

const evidenceHead = `"evidence":{"requested":{"provider":"farol-requested","alias":"alias-requested","accountId":"account-requested","modelId":"model-requested","effort":"effort-requested","mode":"mode-requested","connectorId":"connector-requested","connectorGrantId":"grant-requested","toolsEnabled":true},` +
	`"resolution":{"requestedAlias":"requested-alias","requestedExecutor":"requested-executor","requestedEffort":"requested-effort","requestedMode":"requested-mode","configSHA256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","translationId":"translation","resolved":{"provider":"farol-resolved","alias":"alias-resolved","accountId":"account-resolved","modelId":"model-resolved","effort":"effort-resolved","mode":"mode-resolved","connectorId":"connector-resolved","connectorGrantId":"grant-resolved","toolsEnabled":true}},` +
	`"resolutionSource":"configured",`

const resultTail = `"phase":"delivered","outcome":"completed","code":"CHAT_COMPLETED","text":"Retained answer ☀","complete":true,"acknowledged":true}`

func TestEvidenceOmitsAdmittedAndObservedWhenTheirSourceIsUnknown(t *testing.T) {
	admitted := `"admitted":{"provider":"farol-admitted","alias":"alias-admitted","accountId":"account-admitted","modelId":"model-admitted","effort":"effort-admitted","mode":"mode-admitted","connectorId":"connector-admitted","connectorGrantId":"grant-admitted","toolsEnabled":true},`
	observed := `"observed":{"model":{"source":"public-control","value":"model-value","literal":"Model literal"},"effort":{"source":"unknown","value":"effort-value","literal":"Effort literal"},"mode":{"source":"unknown","value":"","literal":""},"connector":{"source":"public-control","value":"connector-value","literal":"Connector literal"},"observedAtMillis":"9007199254740993"},`
	tail := `"observationSource":"public-control","evidenceId":"evidence","pinnedSource":"pinned"},` + resultTail
	for _, tc := range []struct {
		name   string
		mutate func(*conversationct.Result)
		want   string
	}{
		{"admitted and observed present", func(*conversationct.Result) {}, resultHead + admitted + `"admissionSource":"owner-approved",` + observed + tail},
		{"admission unknown drops admitted", func(r *conversationct.Result) { r.Evidence.AdmissionSource = "unknown" },
			resultHead + `"admissionSource":"unknown",` + observed + tail},
		{"observation unknown drops observed", func(r *conversationct.Result) { r.Evidence.ObservationSource = "unknown" },
			resultHead + admitted + `"admissionSource":"owner-approved","observationSource":"unknown","evidenceId":"evidence","pinnedSource":"pinned"},` + resultTail},
		{"both unknown", func(r *conversationct.Result) {
			r.Evidence.AdmissionSource, r.Evidence.ObservationSource = "unknown", "unknown"
		}, resultHead + `"admissionSource":"unknown","observationSource":"unknown","evidenceId":"evidence","pinnedSource":"pinned"},` + resultTail},
	} {
		result := resultFixture()
		tc.mutate(result)
		s := &history{result: result}
		out := call(t, s, "result", requestKey, "")
		if out.Status != "ok" || out.Code != "" || string(out.Data) != tc.want || s.calls != 1 {
			t.Fatal("result not exact", tc.name, string(out.Data))
		}
	}
}
