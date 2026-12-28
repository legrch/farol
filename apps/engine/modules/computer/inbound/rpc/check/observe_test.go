package check

import (
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func observeCases() []hostPipeCase {
	ok := func(data string) hostPipeWant { return hostPipeWant{status: "ok", data: data} }
	var cases []hostPipeCase

	const observe = "computer.check.observe"
	observeBody := `{"operationId":"` + pipeParent + `"}`
	cases = append(cases, pipeInvalidCases(observe, false, observeBody, `{"operationId":""}`, `{"operationId":5}`, `{"operationId":"!bad"}`, `{}`)...)
	cases = append(cases,
		hostPipeCase{name: "observe/without-scope", method: observe, body: observeBody, entry: pipeCheckEntry(domain.Claimed, nil),
			want: ok(`{"operationId":"` + pipeParent + `","phase":"claimed","delivery":"not_recorded","receiptAvailable":false}`)},
		hostPipeCase{name: "observe/verified", method: observe, body: observeBody,
			entry:     domain.Entry{Request: domain.Request{OperationID: pipeParent}, Phase: domain.Verified, Scope: pipeCheckScope(pipeCheckID), Receipt: &domain.Receipt{CheckID: pipeCheckID, Kind: "status", Digest: pipeDigest("f")}},
			available: true,
			want:      ok(`{"operationId":"` + pipeParent + `","phase":"verified","mode":"status","checkId":"` + pipeCheckID + `","receiptDigest":"` + pipeDigest("f") + `","delivery":"not_recorded","receiptAvailable":true}`)},
		hostPipeCase{name: "observe/late-proof-available", method: observe, body: observeBody, entry: pipeCheckEntry(domain.OutcomeUnknown, pipeCheckScope("")), available: true,
			want: ok(`{"operationId":"` + pipeParent + `","phase":"outcome_unknown","mode":"status","delivery":"not_recorded","receiptAvailable":true}`)},
		hostPipeCase{name: "observe/no-proof", method: observe, body: observeBody, entry: pipeCheckEntry(domain.SendAcknowledged, pipeCheckScope(pipeCheckID)),
			want: ok(`{"operationId":"` + pipeParent + `","phase":"send_acknowledged","mode":"status","checkId":"` + pipeCheckID + `","delivery":"not_recorded","receiptAvailable":false}`)},
	)
	cases = append(cases, pipeCheckFailures(observe, "", observeBody, false)...)
	return cases
}

func TestObserve(t *testing.T) {
	for _, c := range observeCases() {
		t.Run(c.method+"/"+c.name, func(t *testing.T) { runHostPipeCase(t, c) })
	}
}

// Observing reads the attempt and then whether its receipt is available;
// nothing else reaches the owner.
func TestObserveOnlyReads(t *testing.T) {
	owner := runHostPipeCase(t, hostPipeCase{method: "computer.check.observe", body: `{"operationId":"` + pipeParent + `"}`,
		entry: pipeCheckEntry(domain.Claimed, nil),
		want:  hostPipeWant{status: "ok", data: `{"operationId":"` + pipeParent + `","phase":"claimed","delivery":"not_recorded","receiptAvailable":false}`}})
	if len(owner.steps) != 2 || owner.steps[0] != (step{name: "observe", id: pipeParent}) || owner.steps[1] != (step{name: "available", id: pipeParent}) {
		t.Fatalf("observation reached more than a read: %+v", owner.steps)
	}
}
