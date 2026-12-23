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

// capacityCode is the one refusal of a preparation: every page is in use.
const capacityCode = "CHAT_CAPACITY"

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
	p, h, full, e := s.next(ctx, desktop.Uint(in.DeadlineMillis))
	if e != nil {
		return nil, e
	}
	if full {
		return &desktop.Outcome{Status: "refused", Code: capacityCode}, nil
	}
	return desktop.ShapedResult("ChatPrepared", wire.ChatPrepared{ProviderState: p.ProviderState, Handle: h.Wire(), SlotOrdinal: uint32(p.SlotOrdinal), SlotGeneration: desktop.Decimal(p.SlotGeneration), ViewId: p.ViewID, ViewGeneration: desktop.Decimal(p.ViewGeneration), DocumentGeneration: desktop.Decimal(p.DocumentGeneration), ConversationId: p.ConversationID}, nil)
}

// Next gives the oldest queued turn a page and names it.
func (s *Ingress) Next(ctx context.Context, deadline uint64) (handle string, full bool, err error) {
	_, h, full, err := s.next(ctx, deadline)
	return h.ID, full, err
}

func (s *Ingress) next(ctx context.Context, deadline uint64) (p *conversation.Prepared, h Handle, full bool, err error) {
	p, err = s.facade.PrepareNext(ctx, deadline)
	if err != nil {
		// Only this facade's PrepareNext capacity result is known to precede
		// reservation, journal publication and browser IO. Keep the queued
		// handles; this is not permission to replace a request or retry Send.
		// Other methods and every uncertain preparation remain unknown.
		var failure *conversation.Failure
		if p == nil && errors.As(err, &failure) && failure != nil && failure.Source == "chat-conversation" && failure.Retry == "never" && failure.Code == capacityCode {
			return nil, Handle{}, true, nil
		}
		return nil, Handle{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, held := range s.handles {
		if held.Binding == p.Binding {
			return p, held, false, nil
		}
	}
	return nil, Handle{}, false, errPreparedOwnerUnknown
}
