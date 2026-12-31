package turn

import (
	"context"

	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// State reads the exact live owner. It is a projection, never a Send grant, a
// delivery acknowledgement or a claim about the page.
func (c *Capability) State(ctx context.Context, handle string) (turn.TurnBinding, domainconversation.State, error) {
	held, err := c.find(handle)
	if err != nil {
		return turn.TurnBinding{}, domainconversation.State{}, err
	}
	var out domainconversation.State
	err = held.live.WithConversation(ctx, func(state domainconversation.State) error {
		out = state
		return nil
	})
	if err != nil {
		return turn.TurnBinding{}, domainconversation.State{}, err
	}
	return held.binding, out, nil
}
