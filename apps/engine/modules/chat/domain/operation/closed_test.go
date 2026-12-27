package operation

import "testing"

func TestOfflineDrained(t *testing.T) {
	safe := Record{Kind: Readonly, Phase: Retained, HasResult: true, Result: Result{State: Completed}}
	type example struct {
		name              string
		record            Record
		deep, allow, want bool
	}
	cases := []example{
		{"acknowledged shared", Record{Phase: Acknowledged}, false, false, true},
		{"acknowledged deep", Record{Phase: Acknowledged}, true, false, true},
		{"prepared", Record{Phase: Prepared}, true, true, false},
		{"intent", Record{Phase: Intended}, true, true, false},
		{"retained shared", safe, false, true, false},
		{"retained without opt in", safe, true, false, false},
		{"safe completed", safe, true, true, true},
	}
	for _, state := range []State{FailedBeforeSubmit, NotAuthenticated, SendRequested, OutcomeUnknown} {
		record := safe
		record.Result.State = state
		cases = append(cases, example{string(state), record, true, true, state == FailedBeforeSubmit || state == NotAuthenticated})
	}
	for name, modify := range map[string]func(*Record){
		"attachment kind": func(r *Record) { r.Kind = Attachment },
		"missing result":  func(r *Record) { r.HasResult = false },
		"attachments":     func(r *Record) { r.Result.Attachments = 1 },
		"bytes":           func(r *Record) { r.Result.Bytes = 1 },
		"removed cleanup": func(r *Record) { r.Result.Cleanup = Removed },
		"pending cleanup": func(r *Record) { r.Result.Cleanup = PendingCleanup },
	} {
		record := safe
		modify(&record)
		cases = append(cases, example{name, record, true, true, false})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := OfflineDrained(c.record, c.deep, c.allow); got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}
