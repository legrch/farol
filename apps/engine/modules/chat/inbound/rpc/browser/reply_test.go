package browser

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// A reply that names a delivered command but cannot be read as its answer
// spends that command, so a "corrected" reply cannot turn the send into known.
func TestBrowserUnreadableReplyConsumesTheCommandItNames(t *testing.T) {
	for _, variant := range []string{"empty", "extra-field", "duplicate-key", "crossed-command", "broken-json"} {
		t.Run(variant, func(t *testing.T) {
			b, command := exchangeFixture(t)
			reply := served(t, b)["chat.browser.reply"]
			done := beginBrowserCall(b, context.Background(), command)
			polled := nextBrowserCall(t, b)
			var send wire.BrowserSend
			if json.Unmarshal(polled.Body, &send) != nil {
				t.Fatal("bad command")
			}
			raw, _ := json.Marshal(wire.BrowserSent{
				Binding:        send.Binding,
				VerificationId: send.Verification.EvidenceId,
				Status:         "submitted",
				Code:           "",
			})
			id := polled.ID
			encoded, _ := json.Marshal(wire.BrowserReply{
				CommandId: id,
				Kind:      "send",
				Body:      raw,
			})
			corrected := string(encoded)
			unusable := map[string]string{
				"empty":           `{}`,
				"extra-field":     strings.TrimSuffix(corrected, "}") + `,"extra":true}`,
				"duplicate-key":   strings.TrimSuffix(corrected, "}") + `,"kind":"send"}`,
				"crossed-command": strings.Replace(corrected, id, "00000000-0000-4000-8000-000000000009", 1),
				"broken-json":     `{`,
			}[variant]
			for _, want := range []string{unusable, corrected} {
				out, err := reply.Handle(context.Background(), envelope.Request{
					OperationID: id,
					Body:        json.RawMessage(want),
				})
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
	b, command := exchangeFixture(t)
	reply := served(t, b)["chat.browser.reply"]
	done := beginBrowserCall(b, context.Background(), command)
	for len(b.State().Waiting) == 0 {
		time.Sleep(time.Millisecond)
	}
	queued := b.State().Waiting[0].ID
	invalid := func(operation, body string) {
		t.Helper()
		out, err := reply.Handle(context.Background(), envelope.Request{
			OperationID: operation,
			Body:        json.RawMessage(body),
		})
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
	raw, _ := json.Marshal(wire.BrowserSent{
		Binding:        send.Binding,
		VerificationId: send.Verification.EvidenceId,
		Status:         "submitted",
		Code:           "",
	})
	encoded, _ := json.Marshal(wire.BrowserReply{
		CommandId: polled.ID,
		Kind:      "send",
		Body:      raw,
	})
	for _, operation := range []string{"", "other", "00000000-0000-4000-8000-000000000009"} {
		invalid(operation, `{}`)
		invalid(operation, string(encoded))
	}
	out, err := reply.Handle(context.Background(), envelope.Request{
		OperationID: polled.ID,
		Body:        encoded,
	})
	if err != nil || out.Status != "ok" {
		t.Fatal("unrelated reply spent the command", out, err)
	}
	if result := awaitBrowserCall(t, done); result.err != nil {
		t.Fatal(result.err)
	}
}
