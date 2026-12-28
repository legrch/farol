package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Handle is one retained conversation turn as a composition reaches it.
type Handle struct {
	ID           string
	Binding      conversation.Binding
	Conversation *conversation.Handle
	ingress      *Ingress
}

// Send is the Ingress's Send of this turn, and of no other one retained under its
// ID since.
func (h Handle) Send(ctx context.Context, deadline uint64) error {
	_, err := h.ingress.turns.Send(ctx, turnsvc.SendCommand{Handle: h.ID, View: h.Conversation, DeadlineMillis: deadline})
	return err
}

// Wire is the handle as the desktop sees it.
func (h Handle) Wire() wire.ChatHandle {
	return wire.ChatHandle{HandleId: h.ID, Binding: wireBinding(h.Binding)}
}

// Get looks up a retained handle.
func (s *Ingress) Get(id string) (Handle, error) {
	held, err := s.shared.Get(id)
	if err != nil {
		return Handle{}, err
	}
	return s.handle(*held), nil
}

// Retain registers a turn admitted outside the turns' owner, as
// conversation.Turns does.
func (s *Ingress) Retain(id string, binding conversation.Binding, live *conversation.Handle, beforeSend func(context.Context) error) Handle {
	return s.handle(s.shared.Retain(id, binding, live, beforeSend))
}

func (s *Ingress) handle(t conversation.Turn) Handle {
	return Handle{ID: t.ID, Binding: t.Binding, Conversation: t.Conversation, ingress: s}
}
