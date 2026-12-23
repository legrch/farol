// Package dispatch is the desktop adapter of the one method that sends a queued
// turn: chat.conversation.dispatch. The desktop names the turn, and drives the
// page only as its browser half is asked to.
package dispatch

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	service "github.com/legrch/farol/modules/chat/app/services/dispatch"
	"github.com/legrch/farol/transport/desktop"
)

// Owner is the consumer-owned view of the service that sends queued turns.
type Owner interface {
	Send(context.Context, service.SendCommand) (*service.SendResult, error)
}

// Methods exposes the owner. The method leaves the pipe reader: the page's own
// answers arrive on it. Every failure is unknown.
func Methods(owner Owner) map[string]desktop.Method {
	return map[string]desktop.Method{"chat.conversation.dispatch": {Concurrent: true, Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		var body wire.ChatDispatch
		if r.OperationID == "" || desktop.DecodeBody(r, "ChatDispatch", &body) != nil {
			return desktop.InvalidRequest()
		}
		out, err := owner.Send(ctx, service.SendCommand{Handle: body.HandleId})
		if err != nil {
			return nil, err
		}
		return desktop.ShapedResult("ChatDispatched", wire.ChatDispatched{Sent: out.Sent}, nil)
	}}}
}
