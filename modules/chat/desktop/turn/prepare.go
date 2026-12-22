package turn

import (
	"context"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/transport/desktop"
)

var errPreparedOwnerUnknown = errors.New("chat_prepared_owner_unknown")

func (s *Ingress) servePrepare(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ChatDeadline
	if r.OperationID == "" || desktop.DecodeBody(r, "ChatDeadline", &in) != nil {
		return desktop.InvalidRequest()
	}
	// The browser exchange refuses a deadline it could not honor; ask before
	// any reservation.
	if _, e := exchange.Deadline(desktop.Uint(in.DeadlineMillis)); e != nil {
		return desktop.InvalidRequest()
	}
	p, e := s.facade.PrepareNext(ctx, desktop.Uint(in.DeadlineMillis))
	if e != nil {
		// Only this facade's PrepareNext capacity result is known to precede
		// reservation, journal publication and browser IO. Keep the queued
		// handles; this is not permission to replace a request or retry Send.
		// Other methods and every uncertain preparation remain unknown.
		var failure *conversation.Failure
		if p == nil && errors.As(e, &failure) && failure != nil && failure.Source == "chat-conversation" && failure.Retry == "never" && failure.Code == "CHAT_CAPACITY" {
			return &desktop.Outcome{Status: "refused", Code: failure.Code}, nil
		}
		return nil, e
	}
	s.mu.Lock()
	var h Handle
	for _, v := range s.handles {
		if v.Binding == p.Binding {
			h = v
			break
		}
	}
	s.mu.Unlock()
	if h.Conversation == nil {
		return nil, errPreparedOwnerUnknown
	}
	return desktop.ShapedResult("ChatPrepared", wire.ChatPrepared{ProviderState: p.ProviderState, Handle: h.Wire(), SlotOrdinal: uint32(p.SlotOrdinal), SlotGeneration: desktop.Decimal(p.SlotGeneration), ViewId: p.ViewID, ViewGeneration: desktop.Decimal(p.ViewGeneration), DocumentGeneration: desktop.Decimal(p.DocumentGeneration), ConversationId: p.ConversationID}, nil)
}
