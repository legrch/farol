package stop

import (
	"testing"

	journal "github.com/legrch/farol/modules/computer/domain/journal"
)

func statusCases() []hostPipeCase {
	pending := journal.StopEntry{Request: journal.StopRequest{OperationID: "pending-op"}, Phase: journal.StopEffectIntent}
	unresolved := journal.StopEntry{Request: journal.StopRequest{OperationID: "unresolved-op"}, Phase: journal.StopUnresolved}
	complete := journal.StopEntry{Request: journal.StopRequest{OperationID: "complete-op"}, Phase: journal.StopComplete}
	refusedBefore := journal.StopEntry{Request: journal.StopRequest{OperationID: "refused-op"}, Phase: journal.StopRefusedBeforeDispatch}
	ok := func(data string) hostPipeWant { return hostPipeWant{status: "ok", data: data} }
	var cases []hostPipeCase
	const status = "computer.stop.status"
	cases = append(cases, pipeInvalidCases(status, false, `{}`)...)
	cases = append(cases,
		hostPipeCase{name: "status/empty-ledger", method: status, body: `{}`,
			want: ok(`{"present":false,"restricted":false,"entryCount":0,"delivery":"not_recorded"}`)},
		hostPipeCase{name: "status/terminal-entries", method: status, body: `{}`, ledger: journal.StopLedger{Entries: []journal.StopEntry{complete, refusedBefore}},
			want: ok(`{"present":true,"restricted":false,"entryCount":2,"delivery":"not_recorded"}`)},
		hostPipeCase{name: "status/pending", method: status, body: `{}`, ledger: journal.StopLedger{Entries: []journal.StopEntry{complete, pending}},
			want: ok(`{"present":true,"restricted":true,"entryCount":2,"delivery":"not_recorded","pendingOperationId":"pending-op","pendingPhase":"stop_intent"}`)},
		hostPipeCase{name: "status/unresolved", method: status, body: `{}`, ledger: journal.StopLedger{Entries: []journal.StopEntry{unresolved}},
			want: ok(`{"present":true,"restricted":true,"entryCount":1,"delivery":"not_recorded","pendingOperationId":"unresolved-op","pendingPhase":"unresolved"}`)},
		hostPipeCase{name: "status/two-pending-is-unavailable", method: status, body: `{}`, ledger: journal.StopLedger{Entries: []journal.StopEntry{pending, unresolved}},
			want: hostPipeWant{unavailable: true}},
	)
	cases = append(cases, pipeStopFailures(status, "", `{}`)...)
	return cases
}

func TestStatus(t *testing.T) {
	for _, c := range statusCases() {
		t.Run(c.method+"/"+c.name, func(t *testing.T) { runHostPipeCase(t, c) })
	}
}
