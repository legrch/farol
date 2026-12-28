package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
)

// Turn is one retained turn: the ID its host knows it by, the identity it was
// admitted with and its Handle.
type Turn struct {
	ID           string
	Binding      Binding
	Conversation *Handle
	service      turns
}

// Send sends the message of this turn, with the check it was retained with ahead
// of it, and of no other one retained under its ID since.
func (t Turn) Send(ctx context.Context, deadline uint64) error {
	_, err := t.service.Send(ctx, turn.SendCommand{Handle: t.ID, View: t.Conversation, DeadlineMillis: deadline})
	return err
}

// turns is what Turns asks of the owner of the live turns.
type turns interface {
	Retain(context.Context, turn.RetainCommand) (*turn.RetainResult, error)
	Get(context.Context, turn.GetQuery) (*turn.GetResult, error)
	Send(context.Context, turn.SendCommand) (*turn.SendResult, error)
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
// caller mints id before its admission, so no admitted turn is left without one.
func (t *Turns) Retain(id string, binding Binding, live *Handle, beforeSend func(context.Context) error) Turn {
	// The owner refuses only a command without a conversation, and this one has
	// one: an absent live refuses its own calls.
	_, _ = t.service.Retain(context.Background(), turn.RetainCommand{Handle: id, Binding: toBinding(binding), Live: live.retained(), BeforeSend: beforeSend, View: live})
	return Turn{ID: id, Binding: binding, Conversation: live, service: t.service}
}

// Get finds a retained turn. Its Handle is the same one at every call, so a
// consumer can tell a turn that was replaced. With an error the turn is zero.
func (t *Turns) Get(id string) (Turn, error) {
	held, err := t.service.Get(context.Background(), turn.GetQuery{Handle: id, View: t.view})
	if err != nil {
		return Turn{}, err
	}
	handle, ok := held.View.(*Handle)
	if !ok {
		return Turn{}, failure(lifecycle.Invalid)
	}
	return Turn{ID: id, Binding: fromBinding(held.Binding), Conversation: handle, service: t.service}, nil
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
