package session

import (
	"context"
	"errors"
	"slices"
	"testing"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/pkg/envelope"
)

func TestCloseReportsMalformedRequestsAndMapsEveryAnswer(t *testing.T) {
	o := &closer{}
	handle := Methods(o, false)["core.fresh.close"].Handle
	call := func(request envelope.Request) *envelope.Outcome {
		t.Helper()
		out, err := handle(context.Background(), request)
		if err != nil || out == nil {
			t.Fatal(out, err)
		}
		return out
	}
	exact := envelope.Request{OperationID: "operation", Body: []byte(`{}`)}
	out := call(exact)
	if out.Status != "ok" || out.Code != "" || string(out.Data) != `{"drained":true}` {
		t.Fatal("drained", out)
	}
	call(envelope.Request{Body: []byte(`{}`)})
	call(envelope.Request{OperationID: "operation", Body: []byte(`{"extra":true}`)})
	if !slices.Equal(o.commands, []app.CloseCommand{{}, {Malformed: true}, {Malformed: true}}) {
		t.Fatal("admission", o.commands)
	}
	for err, want := range map[error]envelope.Outcome{
		app.Refused:        {Status: "refused", Code: "FRESH_SESSION_CLOSE_REFUSED"},
		app.Unconfirmed:    {Status: "unknown", Code: "FRESH_SESSION_DRAIN_UNCONFIRMED"},
		errors.New("lost"): {Status: "unknown", Code: "FRESH_SESSION_DRAIN_UNCONFIRMED"},
	} {
		o.err = err
		if out = call(exact); out.Status != want.Status || out.Code != want.Code || out.Data != nil {
			t.Fatal(err, out)
		}
	}
}
