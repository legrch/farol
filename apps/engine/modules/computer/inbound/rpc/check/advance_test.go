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
		pipeCheckAdvanceBody("!bad", "dispatch"),
	)...)
	sent := pipeCheckEntry(domain.SendAcknowledged, pipeCheckScope(pipeCheckID))
	cases = append(cases,
		hostPipeCase{name: "advance/dispatch", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "dispatch"),
			entry: pipeCheckEntry(domain.DispatchIntent, pipeCheckScope(pipeCheckID)),
			want:  ok(`{"operationId":"` + pipeParent + `","phase":"dispatch_intent","sendAuthorized":true}`)},
		hostPipeCase{name: "advance/sent", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "sent"), entry: sent,
			want: ok(`{"operationId":"` + pipeParent + `","phase":"send_acknowledged","sendAuthorized":false}`)},
		hostPipeCase{name: "advance/unknown", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "unknown"),
			entry: pipeCheckEntry(domain.OutcomeUnknown, pipeCheckScope(pipeCheckID)),
			want:  ok(`{"operationId":"` + pipeParent + `","phase":"outcome_unknown","sendAuthorized":false}`)},
		hostPipeCase{name: "advance/confirm", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "confirm"), observed: &sent, record: domain.AttachmentRecorded,
			entry: domain.Entry{Request: domain.Request{OperationID: pipeParent}, Phase: domain.Verified, Scope: pipeCheckScope(pipeCheckID), Receipt: &domain.Receipt{CheckID: pipeCheckID, Kind: "status", Digest: pipeDigest("f")}},
			want:  ok(`{"operationId":"` + pipeParent + `","phase":"verified","sendAuthorized":false,"receiptDigest":"` + pipeDigest("f") + `","attachment":"recorded"}`)},
		hostPipeCase{name: "advance/refuse", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "refuse"),
			entry: pipeCheckEntry(domain.RefusedBeforeSend, nil),
			want:  ok(`{"operationId":"` + pipeParent + `","phase":"refused_before_send","sendAuthorized":false}`)},
		hostPipeCase{name: "advance/body-identity-is-this-request", method: advance, operationID: pipeParent, body: pipeCheckAdvanceBody(pipeParent, "dispatch"),
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "advance/body-identity-is-this-request/no-owner", method: advance, operationID: pipeParent, body: pipeCheckAdvanceBody(pipeParent, "dispatch"), noOwner: true,
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
	)
	cases = append(cases, pipeCheckFailures(advance, pipeOp, pipeCheckAdvanceBody(pipeParent, "dispatch"), true)...)
	for _, stage := range []string{"sent", "unknown", "confirm", "refuse"} {
		for _, c := range pipeCheckFailures(advance, pipeOp, pipeCheckAdvanceBody(pipeParent, stage), false) {
			if c.noOwner {
				continue
			}
			c.name = stage + "/" + c.name
			if stage == "confirm" {
				c.observed = &sent
			}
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
		{"sent", step{name: "retain", id: pipeParent, send: true}, false},
		{"unknown", step{name: "retain", id: pipeParent, send: false}, false},
		{"confirm", step{name: "confirm", id: pipeParent}, false},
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

// The confirm answers what became of the record, each value as the wire names it.
func TestConfirmAnswersItsRecord(t *testing.T) {
	for _, record := range []domain.AttachmentRecord{domain.AttachmentRecorded, domain.AttachmentUnverified,
		domain.AttachmentChanged, domain.AttachmentUnsaved} {
		owner := &fakeOwner{c: &hostPipeCase{entry: pipeCheckEntry(domain.Verified, pipeCheckScope(pipeCheckID)), record: record}}
		out, err := New(owner).Advance(t.Context(), &computerv1.CheckAdvanceRequest{OperationId: pipeParent, Stage: "confirm"})
		if err != nil || out.GetAttachment() != string(record) {
			t.Fatal(record, out.GetAttachment(), err)
		}
	}
}

// A stage outside the five is refused by the method itself, before any owner.
func TestAdvanceRefusesAnUnknownStage(t *testing.T) {
	owner := &fakeOwner{c: &hostPipeCase{}}
	out, err := New(owner).Advance(t.Context(), &computerv1.CheckAdvanceRequest{OperationId: pipeParent, Stage: "send"})
	if out != nil || !errors.Is(err, errRequest) || len(owner.steps) != 0 {
		t.Fatalf("an unknown stage was taken: %#v %v", out, err)
	}
}
