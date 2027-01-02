package retained

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// Retain keeps of a finished task what its outcome asks for. An address the
// next start would not open is refused and the earlier file stays. A write that
// did not succeed, refused or unproven, leaves the profile knowing nothing.
func (c *Capability) Retain(ctx context.Context, params capabilityport.RetainConversationParams) (conversation.Known, error) {
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	step := c.saved.Retention(params.Outcome, params.Page.Routed, params.Page.Address)
	if step.Write {
		if err := c.keep(ctx, params.ID, step.Address); err != nil {
			return conversation.Known{}, err
		}
	}
	known := c.known()
	known.Continuity = step.Answer
	return known, nil
}
