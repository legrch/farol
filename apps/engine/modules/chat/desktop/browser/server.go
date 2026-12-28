// Package browser is the Chat desktop adapter of the browser capability: the wire
// mapping of the exchange and the methods the desktop polls and answers.
package browser

import (
	"context"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

// Methods are the poll for the commands of page and the reply to one.
func Methods(page client.Mailbox) map[string]envelope.Method {
	return map[string]envelope.Method{
		"chat.browser.next": {Concurrent: true, Lane: envelope.Lane{Name: "browser", Body: "BrowserNext"}, PeerGone: page.Disconnect, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("BrowserNext", r.Body) != nil {
				return envelope.InvalidRequest()
			}
			var body wire.BrowserNext
			if json.Unmarshal(r.Body, &body) != nil {
				return envelope.InvalidRequest()
			}
			handed, err := page.Next(ctx, envelope.Uint(body.DeadlineMillis))
			if err != nil {
				return &envelope.Outcome{Status: "unavailable", Code: "browser_exchange_unavailable"}, nil
			}
			var value wire.BrowserNextResult
			if handed != nil {
				value.Command = &wire.BrowserCommand{CommandId: handed.ID, Kind: handed.Kind, Body: handed.Body}
			}
			raw, _ := json.Marshal(value)
			return &envelope.Outcome{Status: "ok", Data: raw}, nil
		}},
		"chat.browser.reply": {Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			if r.OperationID == "" || ctx.Err() != nil {
				return envelope.InvalidRequest()
			}
			refused := &envelope.Outcome{Status: "refused", Code: "browser_reply_refused"}
			var body wire.BrowserReply
			if ipc.ValidateJSON(r.Body) != nil || wire.Validate("BrowserReply", r.Body) != nil || json.Unmarshal(r.Body, &body) != nil || r.OperationID != body.CommandId {
				if page.Discard(r.OperationID) {
					return refused, nil
				}
				return envelope.InvalidRequest()
			}
			if err := page.Complete(body.CommandId, body.Kind, body.Body); err != nil {
				return refused, nil
			}
			return &envelope.Outcome{Status: "ok", Data: json.RawMessage(`{}`)}, nil
		}},
	}
}
