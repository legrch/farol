package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// State reads the exact live owner. It is a projection, never a Send grant, a
// delivery acknowledgement or a claim about the page.
func (c *Capability) State(ctx context.Context, handle string) (*capabilityport.StateResult, error) {
	held, err := c.find(handle)
	if err != nil {
		return nil, err
	}
	var out conversation.State
	err = held.live.WithConversation(ctx, func(state conversation.State) error {
		out = state
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &capabilityport.StateResult{
		Binding: held.binding,
		State:   out,
	}, nil
}
