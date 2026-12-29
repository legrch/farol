package check

import (
	"errors"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

func pipeCheckAdvanceBody(op, stage string) string {
	return `{"operationId":"` + op + `","stage":"` + stage + `"}`
}

func advanceCases() []hostPipeCase {
	ok := func(data string) hostPipeWant { return hostPipeWant{status: "ok", data: data} }
	var cases []hostPipeCase

	const advance = "computer.check.advance"
	cases = append(cases, pipeInvalidCases(advance, true, pipeCheckAdvanceBody(pipeParent, "dispatch"),
		`{"operationId":"`+pipeParent+`"}`,
		pipeCheckAdvanceBody(pipeParent, "send"),
		pipeCheckAdvanceBody(pipeParent, ""),
		pipeCheckAdvanceBody(pipeParent, "confirm"),
		pipeCheckAdvanceBody(pipeParent, "unknown"),
		pipeCheckAdvanceBody("!bad", "dispatch"),
	)...)
	sent := pipeCheckEntry(domain.SendAcknowledged, pipeCheckScope(pipeCheckID))
	cases = append(cases,
		hostPipeCase{name: "advance/dispatch", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "dispatch"),
			entry: pipeCheckEntry(domain.DispatchIntent, pipeCheckScope(pipeCheckID)),
			want:  ok(`{"operationId":"` + pipeParent + `","phase":"dispatch_intent","sendAuthorized":true}`)},
		hostPipeCase{name: "advance/sent", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "sent"), entry: sent,
			want: ok(`{"operationId":"` + pipeParent + `","phase":"send_acknowledged","sendAuthorized":false}`)},
		hostPipeCase{name: "advance/refuse", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "refuse"),
			entry: pipeCheckEntry(domain.RefusedBeforeSend, nil),
			want:  ok(`{"operationId":"` + pipeParent + `","phase":"refused_before_send","sendAuthorized":false}`)},
		hostPipeCase{name: "advance/report-before-send", method: advance, operationID: pipeOp,
			body:  `{"operationId":"` + pipeParent + `","stage":"report","page":{"state":"not_authenticated","code":"CHATGPT_PAGE_UNREACHABLE","acknowledged":false}}`,
			entry: pipeCheckEntry(domain.Claimed, nil),
			want:  ok(`{"operationId":"` + pipeParent + `","phase":"refused_before_send","sendAuthorized":false,"outcome":"refused","code":"CHATGPT_ROUTE_UNAVAILABLE"}`)},
		hostPipeCase{name: "advance/report-after-intent", method: advance, operationID: pipeOp,
			body:  `{"operationId":"` + pipeParent + `","stage":"report","page":{"state":"failed_before_submit","acknowledged":false}}`,
			entry: pipeCheckEntry(domain.DispatchIntent, pipeCheckScope(pipeCheckID)),
			want:  ok(`{"operationId":"` + pipeParent + `","phase":"dispatch_intent","sendAuthorized":false,"outcome":"observe"}`)},
		hostPipeCase{name: "advance/missing-facts", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "report"), want: hostPipeWant{status: "refused", code: pipeInvalid}},

		hostPipeCase{name: "advance/body-identity-is-this-request", method: advance, operationID: pipeParent, body: pipeCheckAdvanceBody(pipeParent, "dispatch"),
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "advance/body-identity-is-this-request/no-owner", method: advance, operationID: pipeParent, body: pipeCheckAdvanceBody(pipeParent, "dispatch"), noOwner: true,
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
	)
	cases = append(cases, pipeCheckFailures(advance, pipeOp, pipeCheckAdvanceBody(pipeParent, "dispatch"), true)...)
	for _, stage := range []string{"sent", "refuse"} {
		for _, c := range pipeCheckFailures(advance, pipeOp, pipeCheckAdvanceBody(pipeParent, stage), false) {
			if c.noOwner {
				continue
			}
			c.name = stage + "/" + c.name
			cases = append(cases, c)
		}
	}
	return cases
}

func TestAdvance(t *testing.T) {
	for _, c := range advanceCases() {
		t.Run(c.method+"/"+c.name, func(t *testing.T) { runHostPipeCase(t, c) })
	}
}

// Each stage reaches exactly one owner step for the attempt the body names,
// and only the dispatch stage can authorize a Send.
func TestAdvanceStagesReachTheirOwnStep(t *testing.T) {
	entry := pipeCheckEntry(domain.SendAcknowledged, pipeCheckScope(pipeCheckID))
	for _, c := range []struct {
		stage      string
		want       step
		authorized bool
	}{
		{"dispatch", step{name: "arm", id: pipeParent}, true},
		{"sent", step{name: "record", id: pipeParent}, false},
		{"refuse", step{name: "refuse", id: pipeParent}, false},
	} {
		t.Run(c.stage, func(t *testing.T) {
			owner := runHostPipeCase(t, hostPipeCase{method: "computer.check.advance", operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, c.stage), entry: entry,
				want: hostPipeWant{status: "ok", data: `{"operationId":"` + pipeParent + `","phase":"send_acknowledged","sendAuthorized":` + map[bool]string{false: "false", true: "true"}[c.authorized] + `}`}})
			if len(owner.steps) != 1 || owner.steps[0] != c.want {
				t.Fatalf("stage reached the wrong owner step: %+v", owner.steps)
			}
		})
	}
}

// A stage outside the three is refused by the method itself, before any owner.
func TestAdvanceRefusesAnUnknownStage(t *testing.T) {
	owner := &fakeOwner{c: &hostPipeCase{}}
	for _, stage := range []string{"send", "confirm", "unknown"} {
		out, err := New(owner).Advance(t.Context(), &computerv1.CheckAdvanceRequest{OperationId: pipeParent, Stage: stage})
		if out != nil || !errors.Is(err, errRequest) || len(owner.steps) != 0 {
			t.Fatalf("an unknown stage was taken: %#v %v", out, err)
		}
	}
}
