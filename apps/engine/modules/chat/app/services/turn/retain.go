package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Registry binds the peer to the service that owns the live entries.
type Registry struct{ Turns *Service }

// Retain binds an externally admitted conversation and its guard to one handle.
// A handle never changes recipients or loses its owner during a live send.
func (r Registry) Retain(handle string, binding turn.TurnBinding, live capability.LiveConversation, beforeSend func(context.Context) error) error {
	if live == nil {
		return ErrHandleRefused
	}
	if original, ok := live.Admission(); !ok || original != binding {
		return ErrHandleRefused
	}
	s := r.Turns
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if held := s.entries[handle]; held != nil && (held.binding != binding || held.phase == sending) {
		return ErrHandleRefused
	}
	s.entries[handle] = &entry{binding: binding, live: live, beforeSend: beforeSend}
	return nil
}
