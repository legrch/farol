package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestBrowserExchangeConsumesMalformedReplyWithoutCorrection(t *testing.T) {
	for _, kind := range []string{"crossed-kind", "invalid-body"} {
		t.Run(kind, func(t *testing.T) {
			b, _, command := exchangeFixture(t)
			done := beginBrowserCall(b, context.Background(), command)
			call := nextBrowserCall(t, b)
			reply := wire.BrowserReply{
				CommandId: call.ID,
				Kind:      "send",
				Body:      json.RawMessage(`{}`),
			}
			if kind == "crossed-kind" {
				reply.Kind = "observe"
			}
			if complete(b, reply) == nil {
				t.Fatal("invalid reply accepted")
			}
			if awaitBrowserCall(t, done).err == nil {
				t.Fatal("invalid reply became known success")
			}
			if complete(b, reply) == nil || len(b.queue.State().Waiting) != 0 {
				t.Fatal("invalid completion retried")
			}
		})
	}
}

// Only the exchange proves that a command was not handed out, so no reply that
// cannot be read may claim it.
func TestAnUnreadableReplyProvesNothingAboutTheDelivery(t *testing.T) {
	for _, body := range []string{`{}`, `{`, `[]`} {
		b, _, command := exchangeFixture(t)
		done := beginBrowserCall(b, context.Background(), command)
		call := nextBrowserCall(t, b)
		refused := complete(b, wire.BrowserReply{
			CommandId: call.ID,
			Kind:      "send",
			Body:      json.RawMessage(body),
		})
		result := awaitBrowserCall(t, done)
		for _, err := range []error{refused, result.err} {
			if err == nil || errors.Is(err, clientport.ErrNotHandedOut) {
				t.Fatal(body, err)
			}
		}
	}
}
