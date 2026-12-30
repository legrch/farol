package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Retain binds an externally admitted conversation and its guard to one view.
// A handle never changes recipients or loses its owner during a live send.
func (r Registry) Retain(handle string, binding turn.TurnBinding, live capability.LiveConversation, beforeSend func(context.Context) error, conversation any) (*View, error) {
	if live == nil {
		return nil, ErrHandleRefused
	}
	if original, ok := live.Admission(); !ok || original != binding {
		return nil, ErrHandleRefused
	}
	s := r.Turns
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if held := s.entries[handle]; held != nil && (held.binding != binding || held.phase == sending) {
		return nil, ErrHandleRefused
	}
	view := &View{Handle: handle, Binding: binding, Conversation: conversation}
	s.entries[handle] = &entry{binding: binding, live: live, beforeSend: beforeSend, view: view}
	return view, nil
}
