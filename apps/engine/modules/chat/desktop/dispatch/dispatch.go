// Package dispatch is the desktop adapter of the one method that sends a queued
// turn: chat.conversation.dispatch. The desktop names the turn, and drives the
// page only as its browser half is asked to.
package dispatch

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Owner is the consumer-owned view of the service that sends queued turns.
type Owner interface {
	Send(context.Context, service.SendCommand) (*service.SendResult, error)
}

// Methods exposes the owner. The method leaves the pipe reader: the page's own
// answers arrive on it. A turn whose command no browser was given is refused; every
// other failure is unknown.
func Methods(owner Owner) map[string]envelope.Method {
	return map[string]envelope.Method{"chat.conversation.dispatch": {Concurrent: true, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.ChatDispatch
		if r.OperationID == "" || envelope.DecodeBody(r, "ChatDispatch", &body) != nil {
			return envelope.InvalidRequest()
		}
		out, err := owner.Send(ctx, service.SendCommand{Handle: body.HandleId})
		if errors.Is(err, client.ErrNotHandedOut) {
			return &envelope.Outcome{Status: "refused", Code: conversation.UnavailableCode}, nil
		}
		if err != nil {
			return nil, err
		}
		return envelope.ShapedResult("ChatDispatched", wire.ChatDispatched{Sent: out.Sent}, nil)
	}}}
}
