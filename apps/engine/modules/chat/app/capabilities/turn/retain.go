package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type RetainParams struct {
	Handle     string
	Binding    turn.TurnBinding
	Live       capabilityport.LiveConversation
	BeforeSend func(context.Context) error
}

// Retain binds an externally admitted conversation and its guard to one handle.
// A handle never changes recipients or loses its owner during a live send.
func (c *Capability) Retain(params RetainParams) error {
	if params.Live == nil {
		return capabilityport.ErrHandleRefused
	}
	if original := params.Live.Admission(); original == nil || *original != params.Binding {
		return capabilityport.ErrHandleRefused
	}
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	if held := c.entries[params.Handle]; held != nil && (held.binding != params.Binding || held.phase == sending) {
		return capabilityport.ErrHandleRefused
	}
	c.entries[params.Handle] = &entry{
		binding:    params.Binding,
		live:       params.Live,
		beforeSend: params.BeforeSend,
	}
	return nil
}
