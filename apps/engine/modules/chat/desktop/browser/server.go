package browser

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

func (b *Exchange) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"chat.browser.next": {Concurrent: true, Lane: desktop.Lane{Name: "browser", Body: "BrowserNext"}, PeerGone: b.Disconnect, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("BrowserNext", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var body wire.BrowserNext
			if json.Unmarshal(r.Body, &body) != nil {
				return desktop.InvalidRequest()
			}
			command, err := b.next(ctx, desktop.Uint(body.DeadlineMillis))
			if err != nil {
				return &desktop.Outcome{Status: "unavailable", Code: "browser_exchange_unavailable"}, nil
			}
			value := wire.BrowserNextResult{Command: command}
			raw, _ := json.Marshal(value)
			return &desktop.Outcome{Status: "ok", Data: raw}, nil
		}},
		"chat.browser.reply": {Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || ctx.Err() != nil {
				return desktop.InvalidRequest()
			}
			refused := &desktop.Outcome{Status: "refused", Code: "browser_reply_refused"}
			var body wire.BrowserReply
			if ipc.ValidateJSON(r.Body) != nil || wire.Validate("BrowserReply", r.Body) != nil || json.Unmarshal(r.Body, &body) != nil || r.OperationID != body.CommandId {
				if b.discard(r.OperationID) {
					return refused, nil
				}
				return desktop.InvalidRequest()
			}
			if err := b.complete(body); err != nil {
				return refused, nil
			}
			return &desktop.Outcome{Status: "ok", Data: json.RawMessage(`{}`)}, nil
		}},
	}
}
