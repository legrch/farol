package stop

import (
	"errors"
	"testing"

	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/transport/desktop"
)

// pipeStopFailures are the owner failures the Stop outcome maps, with the
// outcome each one reaches. An unclassified failure is passed through.
func pipeStopFailures(method, op, body string) []hostPipeCase {
	refused := func(code string) hostPipeWant { return hostPipeWant{status: "refused", code: code} }
	return []hostPipeCase{
		{name: "owner-refused", method: method, operationID: op, body: body, err: journal.ErrStopRefused, want: refused(pipeStopRefused)},
		{name: "owner-pending", method: method, operationID: op, body: body, err: journal.ErrStopPending, want: refused(pipeStopPending)},
		{name: "owner-capacity", method: method, operationID: op, body: body, err: journal.ErrStopCapacity, want: refused(pipeStopCapacity)},
		{name: "owner-pending-wrapped", method: method, operationID: op, body: body, err: errors.Join(errors.New("context"), journal.ErrStopPending), want: refused(pipeStopPending)},
		{name: "owner-unknown-passes-through", method: method, operationID: op, body: body, err: journal.ErrStopUnknown, want: hostPipeWant{passErr: true}},
		{name: "owner-unclassified-passes-through", method: method, operationID: op, body: body, err: errors.New("disk full"), want: hostPipeWant{passErr: true}},
		{name: "no-owner", method: method, operationID: op, body: body, noOwner: true, want: hostPipeWant{unavailable: true}},
	}
}

func TestOutcomeMapsTheClosedStopRefusals(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want desktop.Outcome
	}{
		{"refused", journal.ErrStopRefused, desktop.Outcome{Status: "refused", Code: pipeStopRefused}},
		{"pending", journal.ErrStopPending, desktop.Outcome{Status: "refused", Code: pipeStopPending}},
		{"capacity", journal.ErrStopCapacity, desktop.Outcome{Status: "refused", Code: pipeStopCapacity}},
		{"wrapped", errors.Join(errors.New("context"), journal.ErrStopCapacity), desktop.Outcome{Status: "refused", Code: pipeStopCapacity}},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := outcome(nil, c.err)
			if err != nil || out == nil || out.Status != c.want.Status || out.Code != c.want.Code {
				t.Fatalf("wrong outcome: %#v %v", out, err)
			}
		})
	}
	for _, err := range []error{journal.ErrStopUnknown, errors.New("disk full")} {
		if out, got := outcome(nil, err); out != nil || got != err {
			t.Fatalf("unclassified failure was not passed through: %#v %v", out, got)
		}
	}
	out, err := outcome(map[string]int{"n": 1}, nil)
	if err != nil || out == nil || out.Status != "ok" || string(out.Data) != `{"n":1}` {
		t.Fatalf("a result was not published: %#v %v", out, err)
	}
}
