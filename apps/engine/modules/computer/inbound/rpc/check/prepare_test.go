package check

import (
	"strings"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorcheck "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
)

func pipeCheckPrepareBody(op string) string {
	return `{"operationId":"` + op + `","mode":"status","appName":"Farol","model":"temporary-instant","tunnelId":"tunnel-1","workspaceId":"ws-1","challengeDigest":"` + pipeDigest("d") +
		`","computerGeneration":"7","documentDigest":"` + pipeDigest("e") + `"}`
}

func prepareCases() []hostPipeCase {
	ok := func(data string) hostPipeWant { return hostPipeWant{status: "ok", data: data} }
	var cases []hostPipeCase

	const prepare = "computer.check.prepare"
	// The answer names the folder the check is over, not the one that was asked.
	over := func(folder string) *connectorcheck.Scope {
		scope := pipeCheckScope(pipeCheckID)
		scope.WorkspaceID = folder
		return scope
	}
	body := pipeCheckPrepareBody(pipeParent)
	cases = append(cases, pipeInvalidCases(prepare, true, body,
		`{"operationId":"`+pipeParent+`"}`,
		strings.Replace(body, `"status"`, `"other"`, 1),
		strings.Replace(body, "temporary-instant", "other-model", 1),
		strings.Replace(body, `"appName":"Farol"`, `"appName":""`, 1),
		strings.Replace(body, `"computerGeneration":"7"`, `"computerGeneration":"07"`, 1),
		strings.Replace(body, `"workspaceId":"ws-1",`, `"workspaceId":"ws-1","challenge":"has space",`, 1),
		strings.Replace(body, `"workspaceId":"ws-1",`, `"workspaceId":"ws-1","attachmentDigest":"short",`, 1),
		strings.Replace(body, pipeDigest("e"), "short", 1),
	)...)
	cases = append(cases,
		hostPipeCase{name: "prepare/with-check-id", method: prepare, operationID: pipeOp, body: body, prompt: "the prompt",
			entry: domain.Entry{Request: domain.Request{OperationID: pipeParent}, Phase: domain.Prepared, Scope: over("ws-chosen")},
			want: ok(`{"operationId":"` + pipeParent + `","phase":"prepared","mode":"status","checkId":"` + pipeCheckID + `","workspaceId":"ws-chosen","prompt":"the prompt","promptDigest":"` + pipeDigest("2") +
				`","scopeDigest":"` + pipeDigest("1") + `","documentDigest":"` + pipeDigest("e") + `"}`)},
		hostPipeCase{name: "prepare/without-check-id", method: prepare, operationID: pipeOp, body: body, prompt: "the prompt",
			entry: domain.Entry{Request: domain.Request{OperationID: pipeParent}, Phase: domain.Prepared, Scope: pipeCheckScope("")},
			want: ok(`{"operationId":"` + pipeParent + `","phase":"prepared","mode":"status","prompt":"the prompt","promptDigest":"` + pipeDigest("2") +
				`","scopeDigest":"` + pipeDigest("1") + `","documentDigest":"` + pipeDigest("e") + `"}`)},
		hostPipeCase{name: "prepare/body-identity-is-this-request", method: prepare, operationID: pipeParent, body: body,
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "prepare/body-identity-is-this-request/no-owner", method: prepare, operationID: pipeParent, body: body, noOwner: true,
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
	)
	cases = append(cases, pipeCheckFailures(prepare, pipeOp, body, false)...)
	return cases
}

func TestPrepare(t *testing.T) {
	for _, c := range prepareCases() {
		t.Run(c.method+"/"+c.name, func(t *testing.T) { runHostPipeCase(t, c) })
	}
}

// The handler hands the owner the attempt it names and the selection the
// request carried, field for field.
func TestPrepareForwardsTheDecodedRequest(t *testing.T) {
	prepared := runHostPipeCase(t, hostPipeCase{method: "computer.check.prepare", operationID: pipeOp, body: pipeCheckPrepareBody(pipeParent), prompt: "the prompt",
		entry: domain.Entry{Request: domain.Request{OperationID: pipeParent}, Phase: domain.Prepared, Scope: pipeCheckScope(pipeCheckID)},
		want: hostPipeWant{status: "ok", data: `{"operationId":"` + pipeParent + `","phase":"prepared","mode":"status","checkId":"` + pipeCheckID + `","prompt":"the prompt","promptDigest":"` + pipeDigest("2") +
			`","scopeDigest":"` + pipeDigest("1") + `","documentDigest":"` + pipeDigest("e") + `"}`}})
	got := prepared.prepared
	if prepared.preparedID != pipeParent || got.Mode != connectorcheck.Status || got.AppName != "Farol" || got.Model != "temporary-instant" || got.TunnelID != "tunnel-1" ||
		got.WorkspaceID != "ws-1" || got.ChallengeDigest != pipeDigest("d") || got.ComputerGeneration != "7" || got.DocumentDigest != pipeDigest("e") ||
		got.Challenge != "" || got.AttachmentDigest != "" {
		t.Fatalf("selection was not forwarded: %q %+v", prepared.preparedID, got)
	}
}
