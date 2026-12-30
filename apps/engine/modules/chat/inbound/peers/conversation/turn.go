package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	domain "github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Turn is one retained turn: the ID its host knows it by, the identity it was
// admitted with and its Handle.
type Turn struct {
	ID           string
	Binding      Binding
	Conversation *Handle
	service      turns
	original     *turn.View
}

// Send sends the message of this turn, with the check it was retained with ahead
// of it, and of no other one retained under its ID since.
func (t Turn) Send(ctx context.Context, deadline uint64) error {
	if t.service == nil || t.original == nil || t.ID != t.original.Handle ||
		toBinding(t.Binding) != t.original.Binding || t.Conversation != t.original.Conversation {
		return turn.ErrHandleRefused
	}
	return t.service.Send(ctx, t.original, deadline)
}

// turns is what Turns asks of the owner of the live turns.
type turns interface {
	Retain(string, domain.TurnBinding, capability.LiveConversation, func(context.Context) error, any) (*turn.View, error)
	Get(string, func(capability.LiveConversation) any) (*turn.View, error)
	Send(context.Context, *turn.View, uint64) error
}

// Turns reaches the one registry of live turns with the Handles of one Facade. It
// keeps no turn itself.
type Turns struct {
	facade  *Facade
	service turns
}

// NewTurns joins facade to the registry of the turns of the same Chat owner.
func NewTurns(facade *Facade, service turns) *Turns { return &Turns{facade: facade, service: service} }

// Retain registers a turn that was admitted through the Facade and not by the
// registry's owner. beforeSend, if any, runs ahead of its every Send there. The
// caller mints id before admission. A refused registration leaves the previous turn intact.
func (t *Turns) Retain(id string, binding Binding, live *Handle, beforeSend func(context.Context) error) (Turn, error) {
	held, err := t.service.Retain(id, toBinding(binding), live.retained(), beforeSend, live)
	if err != nil {
		return Turn{}, err
	}
	return Turn{ID: id, Binding: binding, Conversation: live, service: t.service, original: held}, nil
}

// Get finds a retained turn. Its Handle is the same one at every call, so a
// consumer can tell a turn that was replaced. With an error the turn is zero.
func (t *Turns) Get(id string) (Turn, error) {
	held, err := t.service.Get(id, t.view)
	if err != nil {
		return Turn{}, err
	}
	handle, ok := held.Conversation.(*Handle)
	if !ok {
		return Turn{}, failure(lifecycle.Invalid)
	}
	return Turn{ID: id, Binding: fromBinding(held.Binding), Conversation: handle, service: t.service, original: held}, nil
}

// view is the Handle of a turn that the registry's owner admitted.
func (t *Turns) view(live capability.LiveConversation) any {
	owned, ok := live.(lifecycle.Live)
	if !ok {
		return nil
	}
	return &Handle{facade: t.facade, current: owned.Conversation}
}

func (h *Handle) retained() lifecycle.Live {
	if h == nil {
		return lifecycle.Live{}
	}
	return h.current.Live()
}
