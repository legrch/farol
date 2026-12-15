package stop

import "testing"

func refusalCases() []hostPipeCase {
	ok := func(data string) hostPipeWant { return hostPipeWant{status: "ok", data: data} }
	var cases []hostPipeCase

	const refuse = "computer.stop.refuse"
	refuseBody := `{"parentOperationId":"` + pipeParent + `"}`
	cases = append(cases, pipeInvalidCases(refuse, true, refuseBody,
		`{"parentOperationId":""}`, `{"parentOperationId":5}`, `{"parentOperationId":"!bad"}`, `{}`)...)
	cases = append(cases,
		hostPipeCase{name: "refuse/success", method: refuse, operationID: pipeOp, body: refuseBody,
			want: ok(`{"parentOperationId":"` + pipeParent + `","phase":"refused_before_stop"}`)},
		hostPipeCase{name: "refuse/parent-is-this-request", method: refuse, operationID: pipeParent, body: refuseBody,
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "refuse/parent-is-this-request/no-owner", method: refuse, operationID: pipeParent, body: refuseBody, noOwner: true,
			want: hostPipeWant{unavailable: true}},
	)
	cases = append(cases, pipeStopFailures(refuse, pipeOp, refuseBody)...)
	return cases
}

func TestRefusal(t *testing.T) {
	for _, c := range refusalCases() {
		t.Run(c.method+"/"+c.name, func(t *testing.T) { runHostPipeCase(t, c) })
	}
}

// The handler hands the owner the parent it names, and nothing else.
func TestRefusalForwardsTheDecodedRequest(t *testing.T) {
	refused := runHostPipeCase(t, hostPipeCase{method: "computer.stop.refuse", operationID: pipeOp, body: `{"parentOperationId":"` + pipeParent + `"}`,
		want: hostPipeWant{status: "ok", data: `{"parentOperationId":"` + pipeParent + `","phase":"refused_before_stop"}`}})
	if len(refused.refused) != 1 || refused.refused[0] != pipeParent {
		t.Fatalf("refusal was not forwarded: %+v", refused.refused)
	}
}
