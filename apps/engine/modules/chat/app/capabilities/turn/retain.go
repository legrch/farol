package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Retain binds an externally admitted conversation and its guard to one handle.
// A handle never changes recipients or loses its owner during a live send.
func (c *Capability) Retain(handle string, binding turn.TurnBinding, live capabilityport.LiveConversation, beforeSend func(context.Context) error) error {
	if live == nil {
		return capabilityport.ErrHandleRefused
	}
	if original, ok := live.Admission(); !ok || original != binding {
		return capabilityport.ErrHandleRefused
	}
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	if held := c.entries[handle]; held != nil && (held.binding != binding || held.phase == sending) {
		return capabilityport.ErrHandleRefused
	}
	c.entries[handle] = &entry{
		binding:    binding,
		live:       live,
		beforeSend: beforeSend,
	}
	return nil
}
