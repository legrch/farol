package stop

import (
	"context"
	"strings"
	"testing"

	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/transport/desktop"
)

// stuckOwner reports a first admission whose intent was not recorded.
type stuckOwner struct{ fakeOwner }

func (o *stuckOwner) Begin(ctx context.Context, proposed journal.StopRequest) (journal.StopEntry, bool, error) {
	entry, _, err := o.fakeOwner.Begin(ctx, proposed)
	entry.Phase = journal.StopAdmissionIntent
	return entry, true, err
}

func pipeStopAdmitBody(op string) string {
	return `{"operationId":"` + op + `","requestDigest":"` + pipeDigest("a") + `","commandKind":"computer.update-commands","commandDigest":"` + pipeDigest("b") +
		`","purpose":"workspace-change","consentDigest":"` + pipeDigest("c") + `","expectedRevision":"3","computerGeneration":"7","connectorGeneration":"1","settingsDigest":"` + pipeDigest("d") +
		`","stopEffectId":"` + pipeStopEffect + `","settingsEffectId":"` + pipeSettingsEffect + `","cleanupEffectId":"` + pipeCleanupEffect + `"}`
}

func admitCases() []hostPipeCase {
	ok := func(data string) hostPipeWant { return hostPipeWant{status: "ok", data: data} }
	var cases []hostPipeCase

	const admit = "computer.stop.admit"
	cases = append(cases, pipeInvalidCases(admit, true, pipeStopAdmitBody(pipeOp),
		`{"operationId":"`+pipeOp+`"}`,
		strings.Replace(pipeStopAdmitBody(pipeOp), pipeDigest("a"), "not-a-digest", 1),
		strings.Replace(pipeStopAdmitBody(pipeOp), "computer.update-commands", "computer.stop", 1),
		strings.Replace(pipeStopAdmitBody(pipeOp), "workspace-change", "update", 1),
		strings.Replace(pipeStopAdmitBody(pipeOp), `"expectedRevision":"3"`, `"expectedRevision":3`, 1),
	)...)
	cases = append(cases,
		hostPipeCase{name: "admit/success", method: admit, operationID: pipeOp, body: pipeStopAdmitBody(pipeOp),
			want: ok(`{"parentOperationId":"` + pipeOp + `","phase":"stop_intent","first":true,"stopEffectId":"` + pipeStopEffect + `","runtimeId":"runtime-1","backendGeneration":"backend-1","buildId":"` + pipeDigest("c") + `"}`)},
		hostPipeCase{name: "admit/replay-is-refused", method: admit, operationID: pipeOp, body: pipeStopAdmitBody(pipeOp), notFirst: true,
			want: hostPipeWant{status: "refused", code: pipeStopRefused}},
		hostPipeCase{name: "admit/body-identity-differs", method: admit, operationID: pipeOp, body: pipeStopAdmitBody(pipeParent),
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "admit/body-identity-differs/no-owner", method: admit, operationID: pipeOp, body: pipeStopAdmitBody(pipeParent), noOwner: true,
			want: hostPipeWant{unavailable: true}},
	)
	cases = append(cases, pipeStopFailures(admit, pipeOp, pipeStopAdmitBody(pipeOp))...)
	return cases
}

func TestAdmit(t *testing.T) {
	for _, c := range admitCases() {
		t.Run(c.method+"/"+c.name, func(t *testing.T) { runHostPipeCase(t, c) })
	}
}

// The handler hands the owner exactly the decoded request, and nothing else.
func TestAdmitForwardsTheDecodedRequest(t *testing.T) {
	admitted := runHostPipeCase(t, hostPipeCase{method: "computer.stop.admit", operationID: pipeOp, body: pipeStopAdmitBody(pipeOp),
		want: hostPipeWant{status: "ok", data: `{"parentOperationId":"` + pipeOp + `","phase":"stop_intent","first":true,"stopEffectId":"` + pipeStopEffect + `","runtimeId":"runtime-1","backendGeneration":"backend-1","buildId":"` + pipeDigest("c") + `"}`}})
	got := admitted.begun
	if got.OperationID != pipeOp || got.RequestDigest != pipeDigest("a") || got.CommandKind != "computer.update-commands" || got.CommandDigest != pipeDigest("b") ||
		got.Purpose != "workspace-change" || got.ConsentDigest != pipeDigest("c") || got.ExpectedRevision != "3" || got.ComputerGeneration != "7" ||
		got.SettingsDigest != pipeDigest("d") || got.StopEffectID != pipeStopEffect || got.SettingsEffectID != pipeSettingsEffect || got.CleanupEffectID != pipeCleanupEffect {
		t.Fatalf("admission was not forwarded: %+v", got)
	}
}

// Only a first admission that reached stop_intent is a permit; the owner's
// word that it was first is not enough on its own.
func TestAdmitRefusesAFirstAdmissionThatIsNotStopIntent(t *testing.T) {
	c := hostPipeCase{method: "computer.stop.admit", operationID: pipeOp, body: pipeStopAdmitBody(pipeOp)}
	owner := &stuckOwner{fakeOwner: fakeOwner{c: &c}}
	out, err := New(owner).Methods()[c.method].Handle(context.Background(), desktop.Request{OperationID: c.operationID, Body: []byte(c.body)})
	if err != nil || out == nil || out.Status != "refused" || out.Code != pipeStopRefused {
		t.Fatalf("an unrecorded intent was admitted: %#v %v", out, err)
	}
}
