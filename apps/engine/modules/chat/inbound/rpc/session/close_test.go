package session

import (
	"context"
	"slices"
	"testing"

	sessionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/pkg/envelope"
)

func TestCloseReportsMalformedRequestsToTheSession(t *testing.T) {
	o := &owner{}
	handle := served(t, o)["core.fresh.close"].Handle
	call := func(request envelope.Request) *envelope.Outcome {
		t.Helper()
		out, err := handle(context.Background(), request)
		if err != nil || out == nil {
			t.Fatal(out, err)
		}
		return out
	}
	out := call(envelope.Request{
		OperationID: "operation",
		Body:        []byte(`{}`),
	})
	if out.Status != "ok" || out.Code != "" || string(out.Data) != `{"drained":true}` {
		t.Fatal("drained", out)
	}
	for _, request := range []envelope.Request{
		{Body: []byte(`{}`)},
		{OperationID: "operation", Body: []byte(`{"extra":true}`)},
		{OperationID: "operation", Body: []byte(`{} {}`)},
		{OperationID: "operation"},
	} {
		if out = call(request); out.Status != "refused" || out.Code != "FRESH_SESSION_CLOSE_REFUSED" || out.Data != nil {
			t.Fatal("malformed", string(request.Body), out)
		}
	}
	malformed := sessionsvc.CloseSessionCommand{Malformed: true}
	if !slices.Equal(o.commands, []sessionsvc.CloseSessionCommand{{}, malformed, malformed, malformed, malformed}) {
		t.Fatal("admission", o.commands)
	}
}
