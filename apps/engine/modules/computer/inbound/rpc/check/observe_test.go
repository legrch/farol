package check

import (
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
)

func observeCases() []hostPipeCase {
	ok := func(data string) hostPipeWant { return hostPipeWant{status: "ok", data: data} }
	var cases []hostPipeCase

	const observe = "computer.check.observe"
	observeBody := `{"operationId":"` + pipeParent + `"}`
	cases = append(cases, pipeInvalidCases(observe, false, observeBody, `{"operationId":""}`, `{"operationId":5}`, `{"operationId":"!bad"}`, `{}`)...)
	cases = append(cases,
		hostPipeCase{name: "observe/without-scope", method: observe, body: observeBody, entry: pipeCheckEntry(domain.Claimed, nil),
			want: ok(`{"operationId":"` + pipeParent + `","phase":"claimed","delivery":"not_recorded","settling":false,"outcome":"unknown","code":"CONNECTION_CHECK_OUTCOME_UNKNOWN"}`)},
		hostPipeCase{name: "observe/verified", method: observe, body: observeBody,
			entry:  domain.Entry{Request: domain.Request{OperationID: pipeParent}, Phase: domain.Verified, Scope: pipeCheckScope(pipeCheckID), Receipt: &domain.Receipt{CheckID: pipeCheckID, Kind: "status", Digest: pipeDigest("f")}},
			record: domain.AttachmentRecorded,
			want:   ok(`{"operationId":"` + pipeParent + `","phase":"verified","mode":"status","checkId":"` + pipeCheckID + `","receiptDigest":"` + pipeDigest("f") + `","delivery":"not_recorded","settling":false,"attachment":"recorded","outcome":"verified"}`)},
		hostPipeCase{name: "observe/verified-and-still-recording", method: observe, body: observeBody,
			entry:    domain.Entry{Request: domain.Request{OperationID: pipeParent}, Phase: domain.Verified, Scope: pipeCheckScope("")},
			settling: true,
			want:     ok(`{"operationId":"` + pipeParent + `","phase":"verified","mode":"status","delivery":"not_recorded","settling":true,"outcome":"observe"}`)},
		hostPipeCase{name: "observe/waiting", method: observe, body: observeBody, entry: pipeCheckEntry(domain.SendAcknowledged, pipeCheckScope(pipeCheckID)), settling: true,
			want: ok(`{"operationId":"` + pipeParent + `","phase":"send_acknowledged","mode":"status","checkId":"` + pipeCheckID + `","delivery":"not_recorded","settling":true,"outcome":"observe"}`)},
	)
	cases = append(cases, pipeCheckFailures(observe, "", observeBody, false)...)
	return cases
}

func TestObserve(t *testing.T) {
	for _, c := range observeCases() {
		t.Run(c.method+"/"+c.name, func(t *testing.T) { runHostPipeCase(t, c) })
	}
}

// Each value of the attachment is answered as the wire names it.
func TestObserveAnswersItsAttachment(t *testing.T) {
	for _, row := range []struct {
		record        domain.AttachmentRecord
		outcome, code string
	}{
		{domain.AttachmentRecorded, "verified", ""},
		{domain.AttachmentUnverified, "verified", ""},
		{domain.AttachmentChanged, "unknown", "CONNECTION_CHECK_OUTCOME_UNKNOWN"},
		{domain.AttachmentUnsaved, "unknown", "SETTINGS_WRITE_FAILED"},
	} {
		entry := pipeCheckEntry(domain.Verified, pipeCheckScope(pipeCheckID))
		entry.Receipt = &domain.Receipt{CheckID: pipeCheckID, Kind: "status", Digest: pipeDigest("f")}
		owner := &fakeOwner{c: &hostPipeCase{entry: entry, record: row.record}}
		server := New(owner)
		request := &computerv1.CheckObserveRequest{OperationId: pipeParent}
		out, err := server.Observe(t.Context(), request)
		if err != nil || out.GetAttachment() != string(row.record) || out.GetOutcome() != row.outcome || out.GetCode() != row.code {
			t.Fatal(row, out, err)
		}
		replay := true
		request.Replay = &replay
		out, err = server.Observe(t.Context(), request)
		if err != nil || out.GetOutcome() != "verified" || out.GetCode() != "" {
			t.Fatal("replay", row, out, err)
		}
	}
}

// Observing is one read; nothing else reaches the owner.
func TestObserveOnlyReads(t *testing.T) {
	owner := runHostPipeCase(t, hostPipeCase{method: "computer.check.observe", body: `{"operationId":"` + pipeParent + `"}`,
		entry: pipeCheckEntry(domain.Claimed, nil),
		want:  hostPipeWant{status: "ok", data: `{"operationId":"` + pipeParent + `","phase":"claimed","delivery":"not_recorded","settling":false,"outcome":"unknown","code":"CONNECTION_CHECK_OUTCOME_UNKNOWN"}`}})
	if len(owner.steps) != 1 || owner.steps[0] != (step{name: "observe", id: pipeParent}) {
		t.Fatalf("observation reached more than a read: %+v", owner.steps)
	}
}
