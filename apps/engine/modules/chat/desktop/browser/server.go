package browser

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

func (b *Exchange) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"chat.browser.next": {Concurrent: true, Lane: envelope.Lane{Name: "browser", Body: "BrowserNext"}, PeerGone: b.Disconnect, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("BrowserNext", r.Body) != nil {
				return envelope.InvalidRequest()
			}
			var body wire.BrowserNext
			if json.Unmarshal(r.Body, &body) != nil {
				return envelope.InvalidRequest()
			}
			command, err := b.next(ctx, envelope.Uint(body.DeadlineMillis))
			if err != nil {
				return &envelope.Outcome{Status: "unavailable", Code: "browser_exchange_unavailable"}, nil
			}
			value := wire.BrowserNextResult{Command: command}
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
				if b.discard(r.OperationID) {
					return refused, nil
				}
				return envelope.InvalidRequest()
			}
			if err := b.complete(body); err != nil {
				return refused, nil
			}
			return &envelope.Outcome{Status: "ok", Data: json.RawMessage(`{}`)}, nil
		}},
	}
}
