package turn

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// View belongs to one registration. Even retaining the same conversation again
// creates a different view. The peer keeps the original and publishes a copy.
type View struct {
	Handle       string
	Binding      turn.TurnBinding
	Conversation any
}

// Get constructs the peer's handle once under the gate. build only maps a value.
func (r Registry) Get(handle string, build func(capability.LiveConversation) any) (*View, error) {
	s := r.Turns
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	held := s.entries[handle]
	if held == nil {
		return nil, ErrHandleRefused
	}
	if held.view == nil {
		if build == nil {
			return nil, ErrHandleRefused
		}
		conversation := build(held.live)
		if conversation == nil {
			return nil, ErrHandleRefused
		}
		held.view = &View{Handle: handle, Binding: held.binding, Conversation: conversation}
	}
	return held.view, nil
}
