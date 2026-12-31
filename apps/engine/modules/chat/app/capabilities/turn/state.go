package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// State reads the exact live owner. It is a projection, never a Send grant, a
// delivery acknowledgement or a claim about the page.
func (c *Capability) State(ctx context.Context, handle string) (turn.TurnBinding, conversation.State, error) {
	held, err := c.find(handle)
	if err != nil {
		return turn.TurnBinding{}, conversation.State{}, err
	}
	var out conversation.State
	err = held.live.WithConversation(ctx, func(state conversation.State) error {
		out = state
		return nil
	})
	if err != nil {
		return turn.TurnBinding{}, conversation.State{}, err
	}
	return held.binding, out, nil
}
