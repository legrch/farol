package stop

import (
	"testing"

	journal "github.com/legrch/farol/modules/computer/domain/journal"
)

func pipeStopAdvanceBody(parent, phase string) string {
	return `{"parentOperationId":"` + parent + `","phase":"` + phase + `"}`
}

func transitionCases() []hostPipeCase {
	ok := func(data string) hostPipeWant { return hostPipeWant{status: "ok", data: data} }
	var cases []hostPipeCase

	const advance = "computer.stop.advance"
	cases = append(cases, pipeInvalidCases(advance, true, pipeStopAdvanceBody(pipeParent, "cleanup_intent"),
		`{"parentOperationId":"`+pipeParent+`"}`,
		pipeStopAdvanceBody(pipeParent, "stop_intent"),
		pipeStopAdvanceBody("!bad", "cleanup_intent"),
		`{"parentOperationId":"`+pipeParent+`","phase":"stop_ack","closure":{}}`,
		`{"parentOperationId":"`+pipeParent+`","phase":"cleanup_intent","settingsAck":null}`,
	)...)
	cases = append(cases,
		hostPipeCase{name: "advance/success", method: advance, operationID: pipeOp, body: pipeStopAdvanceBody(pipeParent, "cleanup_intent"),
			want: ok(`{"parentOperationId":"` + pipeParent + `","phase":"cleanup_intent","delivery":"not_recorded"}`)},
		hostPipeCase{name: "advance/parent-is-this-request", method: advance, operationID: pipeParent, body: pipeStopAdvanceBody(pipeParent, "cleanup_intent"),
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "advance/parent-is-this-request/no-owner", method: advance, operationID: pipeParent, body: pipeStopAdvanceBody(pipeParent, "cleanup_intent"), noOwner: true,
			want: hostPipeWant{unavailable: true}},
	)
	cases = append(cases, pipeStopFailures(advance, pipeOp, pipeStopAdvanceBody(pipeParent, "cleanup_intent"))...)
	return cases
}

func TestTransition(t *testing.T) {
	for _, c := range transitionCases() {
		t.Run(c.method+"/"+c.name, func(t *testing.T) { runHostPipeCase(t, c) })
	}
}

// The handler hands the owner the parent, the phase and exactly the evidence
// the request carried, each in its own slot.
func TestTransitionForwardsTheDecodedRequest(t *testing.T) {
	closure := `{"effectId":"effect-1","backendGeneration":"backend-1","runtimeId":"runtime-1","lifecycleId":"life-1","stopRevision":"4","preparationRevision":"5","closureOperationId":"close-1","closureDigest":"` + pipeDigest("e") + `"}`
	acked := runHostPipeCase(t, hostPipeCase{method: "computer.stop.advance", operationID: pipeOp,
		body: `{"parentOperationId":"` + pipeParent + `","phase":"stop_ack","closure":` + closure + `}`,
		want: hostPipeWant{status: "ok", data: `{"parentOperationId":"` + pipeParent + `","phase":"stop_ack","delivery":"not_recorded"}`}})
	if len(acked.advanced) != 1 || acked.advanced[0].parentID != pipeParent || acked.advanced[0].phase != journal.StopAcknowledged ||
		acked.advanced[0].closure == nil || acked.advanced[0].closure.ClosureOperationID != "close-1" || acked.advanced[0].closure.LifecycleID != "life-1" || acked.advanced[0].closure.StopRevision != "4" ||
		acked.advanced[0].plan != nil || acked.advanced[0].settings != nil || acked.advanced[0].cleanup != nil {
		t.Fatalf("closure was not forwarded: %+v", acked.advanced)
	}
	plan := `{"effectId":"effect-2","expectedRevision":"1","expectedDigest":"` + pipeDigest("a") + `","nextRevision":"2","nextDigest":"` + pipeDigest("b") + `","computerGeneration":"7","connectorGeneration":"1","consentDigest":"` + pipeDigest("c") + `"}`
	planned := runHostPipeCase(t, hostPipeCase{method: "computer.stop.advance", operationID: pipeOp,
		body: `{"parentOperationId":"` + pipeParent + `","phase":"settings_intent","settingsIntent":` + plan + `}`,
		want: hostPipeWant{status: "ok", data: `{"parentOperationId":"` + pipeParent + `","phase":"settings_intent","delivery":"not_recorded"}`}})
	if len(planned.advanced) != 1 || planned.advanced[0].plan == nil || planned.advanced[0].plan.NextRevision != "2" || planned.advanced[0].plan.EffectID != "effect-2" ||
		planned.advanced[0].closure != nil || planned.advanced[0].settings != nil || planned.advanced[0].cleanup != nil {
		t.Fatalf("settings intent was not forwarded: %+v", planned.advanced)
	}
	receipt := `{"effectId":"effect-3","revision":"2","documentDigest":"` + pipeDigest("e") + `","computerGeneration":"7","connectorGeneration":"1","consentDigest":"` + pipeDigest("c") + `"}`
	settled := runHostPipeCase(t, hostPipeCase{method: "computer.stop.advance", operationID: pipeOp,
		body: `{"parentOperationId":"` + pipeParent + `","phase":"settings_ack","settingsAck":` + receipt + `}`,
		want: hostPipeWant{status: "ok", data: `{"parentOperationId":"` + pipeParent + `","phase":"settings_ack","delivery":"not_recorded"}`}})
	if len(settled.advanced) != 1 || settled.advanced[0].settings == nil || settled.advanced[0].settings.EffectID != "effect-3" ||
		settled.advanced[0].closure != nil || settled.advanced[0].plan != nil || settled.advanced[0].cleanup != nil {
		t.Fatalf("settings ack was not forwarded: %+v", settled.advanced)
	}
	cleanup := `{"effectId":"effect-4","backendGeneration":"backend-1","runtimeId":"runtime-1","digest":"` + pipeDigest("e") + `"}`
	cleaned := runHostPipeCase(t, hostPipeCase{method: "computer.stop.advance", operationID: pipeOp,
		body: `{"parentOperationId":"` + pipeParent + `","phase":"cleanup_ack","cleanupAck":` + cleanup + `}`,
		want: hostPipeWant{status: "ok", data: `{"parentOperationId":"` + pipeParent + `","phase":"cleanup_ack","delivery":"not_recorded"}`}})
	if len(cleaned.advanced) != 1 || cleaned.advanced[0].cleanup == nil || cleaned.advanced[0].cleanup.EffectID != "effect-4" ||
		cleaned.advanced[0].closure != nil || cleaned.advanced[0].plan != nil || cleaned.advanced[0].settings != nil {
		t.Fatalf("cleanup ack was not forwarded: %+v", cleaned.advanced)
	}
}
