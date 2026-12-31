package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Retain binds an externally admitted conversation and its guard to one handle.
// A handle never changes recipients or loses its owner during a live send.
func (r retaining) Retain(handle string, binding turn.TurnBinding, live capability.LiveConversation, beforeSend func(context.Context) error) error {
	if live == nil {
		return ErrHandleRefused
	}
	if original, ok := live.Admission(); !ok || original != binding {
		return ErrHandleRefused
	}
	s := r.s
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if held := s.entries[handle]; held != nil && (held.binding != binding || held.phase == sending) {
		return ErrHandleRefused
	}
	s.entries[handle] = &entry{binding: binding, live: live, beforeSend: beforeSend}
	return nil
}

// retaining is Retain for the published contract. The conversation and the check
// of its every Send are live objects of one call, never fields of a command.
type retaining struct{ s *Service }

// For binds the retaining of live objects to s.
func For(s *Service) retaining {
	return retaining{s: s}
}
