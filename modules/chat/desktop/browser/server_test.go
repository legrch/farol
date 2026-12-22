package browser

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	port "github.com/legrch/farol/modules/chat/app/port/browser"
	"github.com/legrch/farol/transport/desktop"
)

func TestBrowserExchangeMethods(t *testing.T) {
	b, _, command := exchangeFixture(t)
	methods := b.Methods()
	next, reply := methods["chat.browser.next"], methods["chat.browser.reply"]
	if len(methods) != 2 || !next.Concurrent || reply.Concurrent || next.AfterReply != nil || reply.AfterReply != nil {
		t.Fatal("method table changed")
	}
	call := func(method desktop.Method, ctx context.Context, operation, body, status, code, data string) {
		t.Helper()
		out, err := method.Handle(ctx, desktop.Request{OperationID: operation, Body: json.RawMessage(body)})
		if err != nil || out.Status != status || out.Code != code || string(out.Data) != data {
			t.Fatalf("outcome = %+v %v, want %s %s %s", out, err, status, code, data)
		}
	}
	invalid := func(method desktop.Method, ctx context.Context, operation, body string) {
		t.Helper()
		call(method, ctx, operation, body, "refused", "invalid_ingress_request", "")
	}
	soon := func() string {
		return `{"deadlineMillis":"` + desktop.Decimal(uint64(time.Now().Add(20*time.Millisecond).UnixMilli())) + `"}`
	}
	live := context.Background()
	invalid(next, live, "operation", soon())
	invalid(next, live, "", `{`)
	invalid(next, live, "", `{}`)
	invalid(next, live, "", `{"deadlineMillis":"1","deadlineMillis":"1"}`)
	call(next, live, "", `{"deadlineMillis":"1"}`, "unavailable", "browser_exchange_unavailable", "")
	call(next, live, "", soon(), "ok", "", `{}`)

	done := beginBrowserCall(b, live, port.DisposeCommand{Lease: command.Binding.Lease, DeadlineMillis: command.DeadlineMillis})
	out, err := next.Handle(live, desktop.Request{Body: json.RawMessage(`{"deadlineMillis":"` + desktop.Decimal(uint64(time.Now().Add(time.Second).UnixMilli())) + `"}`)})
	if err != nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	var result wire.BrowserNextResult
	if err := json.Unmarshal(out.Data, &result); err != nil || result.Command == nil || result.Command.Kind != "dispose" {
		t.Fatal("command not delivered", err)
	}
	var disposed wire.BrowserDispose
	if err := json.Unmarshal(result.Command.Body, &disposed); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(wire.BrowserDisposed{Lease: disposed.Lease, Confirmed: true})
	id := result.Command.CommandId
	encoded, _ := json.Marshal(wire.BrowserReply{CommandId: id, Kind: "dispose", Body: raw})
	canceled, cancel := context.WithCancel(live)
	cancel()
	invalid(reply, live, "", string(encoded))
	invalid(reply, live, "other", string(encoded))
	invalid(reply, canceled, id, string(encoded))
	invalid(reply, live, id, `{}`)
	call(reply, live, id, string(encoded), "ok", "", `{}`)
	if result := awaitBrowserCall(t, done); result.err != nil {
		t.Fatal(result.err)
	}
	call(reply, live, id, string(encoded), "refused", "browser_reply_refused", "")
}
