package lifecycle

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Live is c for a holder of live turns. An absent c refuses every call.
func (c *Conversation) Live() Live { return Live{c} }

// Conversations is this owner as the service of live turns asks for it. It
// names in the port's words the failures that lose nothing.
type Conversations struct{ owner *Service }

var _ capability.Conversations = (*Conversations)(nil)

// NewConversations returns the port over owner.
func NewConversations(owner *Service) *Conversations { return &Conversations{owner: owner} }

func (c *Conversations) Create(ctx context.Context, input domainconversation.Input) (capability.LiveConversation, error) {
	created, err := c.owner.CreateConversation(ctx, CreateConversationCommand{Input: input})
	if created == nil {
		return nil, err
	}
	return created.Conversation.Live(), err
}

func (c *Conversations) CreateAuthorized(ctx context.Context, input domainconversation.Input, authorization capability.SendAuthorization) (capability.LiveConversation, error) {
	created, err := c.owner.CreateConversationAuthorized(ctx, CreateConversationAuthorizedCommand{Input: input, Authorization: authorization})
	if created == nil {
		return nil, err
	}
	return created.Conversation.Live(), err
}

// Follow refuses a conversation that this owner did not admit.
func (c *Conversations) Follow(ctx context.Context, previous capability.LiveConversation, input domainconversation.Input) (capability.LiveConversation, error) {
	live, ok := previous.(Live)
	if !ok {
		return nil, Invalid
	}
	followed, err := c.owner.FollowConversation(ctx, FollowConversationCommand{Previous: live.Conversation, Input: input})
	if followed == nil {
		return nil, err
	}
	return followed.Conversation.Live(), err
}

// PrepareNext names the turn that the reserved page belongs to. Only the refusal
// of the preparation itself precedes the reservation, its journal write and the
// page, so only there are a full house and a held journal known.
func (c *Conversations) PrepareNext(ctx context.Context, deadline uint64) (*turn.TurnBinding, error) {
	prepared, err := c.owner.PrepareNext(ctx, PrepareNextCommand{DeadlineMillis: deadline})
	if err != nil {
		if prepared != nil {
			return &prepared.Withdrawn, known(err, Unavailable, client.ErrNotHandedOut)
		}
		return nil, busy(known(err, turn.Capacity, capability.ErrFull))
	}
	named, err := c.owner.PreparedOwner(ctx, PreparedOwnerQuery{Binding: prepared.Binding})
	if err != nil {
		return nil, err
	}
	return &named.Binding, nil
}

// Live is one Conversation as the port sees it: the same turn, with the failures
// that lose nothing in the port's words. The acknowledgements have none.
type Live struct{ *Conversation }

var _ capability.LiveConversation = Live{}

func (l Live) Admission() (turn.TurnBinding, bool) {
	if l.Conversation == nil || l.owner == nil || l.handle == nil {
		return turn.TurnBinding{}, false
	}
	return l.handle.fixed, true
}

func (l Live) Send(ctx context.Context, deadline uint64) error {
	return known(busy(l.Conversation.Send(ctx, deadline)), Unavailable, client.ErrNotHandedOut)
}

func (l Live) Observe(ctx context.Context, deadline uint64) error {
	return known(busy(l.Conversation.Observe(ctx, deadline)), Unavailable, client.ErrNotHandedOut)
}

func (l Live) WithConversation(ctx context.Context, inspect func(domainconversation.State) error) error {
	return busy(l.Conversation.WithConversation(ctx, inspect))
}

func (l Live) Result(ctx context.Context) (*domainconversation.Result, error) {
	result, err := l.Conversation.Result(ctx)
	return result, busy(err)
}

// AcknowledgeResult checks the immutable admission. The journal transition
// still requires the retained result of this same handle under the owner gate.
func (l Live) AcknowledgeResult(ctx context.Context, binding turn.TurnBinding, resultID string) error {
	original, ok := l.Admission()
	if !ok {
		return Invalid
	}
	if original != binding {
		return turn.Correlation
	}
	return l.Conversation.Acknowledge(ctx, resultID)
}

func (l Live) Events(ctx context.Context, after uint64) ([]stream.Frame, error) {
	frames, err := l.Conversation.Events(ctx, after)
	return frames, busy(err)
}

func busy(err error) error { return known(err, Busy, capability.ErrBusy) }

// known makes err also the port's sentinel when it is code, and leaves every
// other error as it is.
func known(err, code, sentinel error) error {
	if !errors.Is(err, code) {
		return err
	}
	return classified{error: err, sentinel: sentinel}
}

// classified reads as the original error, which stays reachable.
type classified struct {
	error
	sentinel error
}

func (c classified) Unwrap() []error { return []error{c.sentinel, c.error} }
