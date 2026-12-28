package check

import (
	"strings"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func pipeCheckClaimBody(op string) string {
	return `{"operationId":"` + op + `","fingerprint":"` + pipeDigest("a") + `"}`
}

func claimCases() []hostPipeCase {
	ok := func(data string) hostPipeWant { return hostPipeWant{status: "ok", data: data} }
	var cases []hostPipeCase

	const claim = "computer.check.claim"
	cases = append(cases, pipeInvalidCases(claim, true, pipeCheckClaimBody(pipeOp),
		`{"operationId":"`+pipeOp+`"}`,
		strings.Replace(pipeCheckClaimBody(pipeOp), pipeDigest("a"), strings.Repeat("A", 64), 1),
		strings.Replace(pipeCheckClaimBody(pipeOp), pipeDigest("a"), "short", 1),
		pipeCheckClaimBody("!bad"),
	)...)
	cases = append(cases,
		hostPipeCase{name: "claim/first", method: claim, operationID: pipeOp, body: pipeCheckClaimBody(pipeOp),
			entry: domain.Entry{Request: domain.Request{OperationID: pipeOp}, Phase: domain.Claimed},
			want:  ok(`{"operationId":"` + pipeOp + `","phase":"claimed","first":true}`)},
		hostPipeCase{name: "claim/replay", method: claim, operationID: pipeOp, body: pipeCheckClaimBody(pipeOp), notFirst: true,
			entry: domain.Entry{Request: domain.Request{OperationID: pipeOp}, Phase: domain.SendAcknowledged},
			want:  ok(`{"operationId":"` + pipeOp + `","phase":"send_acknowledged","first":false}`)},
		hostPipeCase{name: "claim/body-identity-differs", method: claim, operationID: pipeOp, body: pipeCheckClaimBody(pipeParent),
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "claim/body-identity-differs/no-owner", method: claim, operationID: pipeOp, body: pipeCheckClaimBody(pipeParent), noOwner: true,
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
	)
	cases = append(cases, pipeCheckFailures(claim, pipeOp, pipeCheckClaimBody(pipeOp), false)...)
	return cases
}

func TestClaim(t *testing.T) {
	for _, c := range claimCases() {
		t.Run(c.method+"/"+c.name, func(t *testing.T) { runHostPipeCase(t, c) })
	}
}

// The handler hands the owner the attempt and the fingerprint it names.
func TestClaimForwardsTheDecodedRequest(t *testing.T) {
	claimed := runHostPipeCase(t, hostPipeCase{method: "computer.check.claim", operationID: pipeOp, body: pipeCheckClaimBody(pipeOp),
		entry: domain.Entry{Request: domain.Request{OperationID: pipeOp}, Phase: domain.Claimed},
		want:  hostPipeWant{status: "ok", data: `{"operationId":"` + pipeOp + `","phase":"claimed","first":true}`}})
	if claimed.claimedID != pipeOp || claimed.claimedFP != pipeDigest("a") {
		t.Fatalf("claim was not forwarded: %q %q", claimed.claimedID, claimed.claimedFP)
	}
}
