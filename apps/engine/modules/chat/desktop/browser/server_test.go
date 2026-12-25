package browser

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// The bubble's clock stands still while a call runs, so a slow machine cannot
// spend a short deadline before the call is admitted.
func TestBrowserExchangeMethods(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _, command := exchangeFixture(t)
		methods := b.Methods()
		next, reply := methods["chat.browser.next"], methods["chat.browser.reply"]
		if len(methods) != 2 || !next.Concurrent || reply.Concurrent || next.AfterReply != nil || reply.AfterReply != nil {
			t.Fatal("method table changed")
		}
		if next.Lane != (envelope.Lane{Name: "browser", Body: "BrowserNext"}) || reply.Lane != (envelope.Lane{}) {
			t.Fatal("read lane changed", next.Lane, reply.Lane)
		}
		call := func(method envelope.Method, ctx context.Context, operation, body, status, code, data string) {
			t.Helper()
			out, err := method.Handle(ctx, envelope.Request{OperationID: operation, Body: json.RawMessage(body)})
			if err != nil || out.Status != status || out.Code != code || string(out.Data) != data {
				t.Fatalf("outcome = %+v %v, want %s %s %s", out, err, status, code, data)
			}
		}
		invalid := func(method envelope.Method, ctx context.Context, operation, body string) {
			t.Helper()
			call(method, ctx, operation, body, "refused", "invalid_ingress_request", "")
		}
		soon := func() string {
			return `{"deadlineMillis":"` + envelope.Decimal(uint64(time.Now().Add(20*time.Millisecond).UnixMilli())) + `"}`
		}
		live := context.Background()
		invalid(next, live, "operation", soon())
		invalid(next, live, "", `{`)
		invalid(next, live, "", `{}`)
		invalid(next, live, "", `{"deadlineMillis":"1","deadlineMillis":"1"}`)
		call(next, live, "", `{"deadlineMillis":"1"}`, "unavailable", "browser_exchange_unavailable", "")
		call(next, live, "", soon(), "ok", "", `{}`)

		done := beginBrowserCall(b, live, bridge.DisposeCommand{Lease: command.Binding.Lease, DeadlineMillis: command.DeadlineMillis})
		out, err := next.Handle(live, envelope.Request{Body: json.RawMessage(`{"deadlineMillis":"` + envelope.Decimal(uint64(time.Now().Add(time.Second).UnixMilli())) + `"}`)})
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
		call(reply, live, id, string(encoded), "ok", "", `{}`)
		if result := awaitBrowserCall(t, done); result.err != nil {
			t.Fatal(result.err)
		}
		call(reply, live, id, string(encoded), "refused", "browser_reply_refused", "")
	})
}

// A reply that names a delivered command but cannot be read as its answer
// spends that command, so a "corrected" reply cannot turn the send into known.
func TestBrowserUnreadableReplyConsumesTheCommandItNames(t *testing.T) {
	for _, variant := range []string{"empty", "extra-field", "duplicate-key", "crossed-command", "broken-json"} {
		t.Run(variant, func(t *testing.T) {
			b, _, command := exchangeFixture(t)
			reply := b.Methods()["chat.browser.reply"]
			done := beginBrowserCall(b, context.Background(), command)
			polled := nextBrowserCall(t, b)
			var send wire.BrowserSend
			if json.Unmarshal(polled.Body, &send) != nil {
				t.Fatal("bad command")
			}
			raw, _ := json.Marshal(wire.BrowserSent{Binding: send.Binding, VerificationId: send.Verification.EvidenceId, Status: "submitted", Code: ""})
			id := polled.CommandId
			encoded, _ := json.Marshal(wire.BrowserReply{CommandId: id, Kind: "send", Body: raw})
			corrected := string(encoded)
			unusable := map[string]string{
				"empty":           `{}`,
				"extra-field":     strings.TrimSuffix(corrected, "}") + `,"extra":true}`,
				"duplicate-key":   strings.TrimSuffix(corrected, "}") + `,"kind":"send"}`,
				"crossed-command": strings.Replace(corrected, id, "00000000-0000-4000-8000-000000000009", 1),
				"broken-json":     `{`,
			}[variant]
			for _, want := range []string{unusable, corrected} {
				out, err := reply.Handle(context.Background(), envelope.Request{OperationID: id, Body: json.RawMessage(want)})
				if err != nil || out.Status != "refused" || out.Code != "browser_reply_refused" {
					t.Fatalf("outcome = %+v %v for %s", out, err, want)
				}
			}
			if out := awaitBrowserCall(t, done); out.err == nil || out.reply != nil {
				t.Fatal("send became known", out)
			}
		})
	}
}

// Only the operation ID of a delivered command spends anything.
func TestBrowserUnrelatedReplyConsumesNothing(t *testing.T) {
	b, _, command := exchangeFixture(t)
	reply := b.Methods()["chat.browser.reply"]
	done := beginBrowserCall(b, context.Background(), command)
	for len(b.queue.State().Waiting) == 0 {
		time.Sleep(time.Millisecond)
	}
	queued := b.queue.State().Waiting[0].ID
	invalid := func(operation, body string) {
		t.Helper()
		out, err := reply.Handle(context.Background(), envelope.Request{OperationID: operation, Body: json.RawMessage(body)})
		if err != nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
			t.Fatalf("outcome = %+v %v", out, err)
		}
	}
	// Not yet delivered: nothing can be answering it.
	invalid(queued, `{}`)
	polled := nextBrowserCall(t, b)
	var send wire.BrowserSend
	if json.Unmarshal(polled.Body, &send) != nil {
		t.Fatal("bad command")
	}
	raw, _ := json.Marshal(wire.BrowserSent{Binding: send.Binding, VerificationId: send.Verification.EvidenceId, Status: "submitted", Code: ""})
	encoded, _ := json.Marshal(wire.BrowserReply{CommandId: polled.CommandId, Kind: "send", Body: raw})
	for _, operation := range []string{"", "other", "00000000-0000-4000-8000-000000000009"} {
		invalid(operation, `{}`)
		invalid(operation, string(encoded))
	}
	out, err := reply.Handle(context.Background(), envelope.Request{OperationID: polled.CommandId, Body: encoded})
	if err != nil || out.Status != "ok" {
		t.Fatal("unrelated reply spent the command", out, err)
	}
	if result := awaitBrowserCall(t, done); result.err != nil {
		t.Fatal(result.err)
	}
}
