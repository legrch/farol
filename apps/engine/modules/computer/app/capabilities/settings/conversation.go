package settings

import (
	"context"
	"errors"
)

var errConversation = errors.New("ChatGPT outcome unavailable")

// Conversations observes the published ChatGPT outcome for a conversation reset.
type Conversations struct{ Settings *Capability }

// Observe takes the fact and its invalidation together. A caller waiting for
// its own gate can check freshness without calling back into Computer.
func (c Conversations) Observe(ctx context.Context) (unknown bool, changed <-chan struct{}, err error) {
	s := c.Settings
	if s == nil {
		return false, nil, errConversation
	}
	s.mu.lock()
	defer s.mu.unlock()
	shown := s.shown()
	if shown.Document == nil || shown.Unread || s.fenced || s.quiet || ctx.Err() != nil {
		return false, nil, errConversation
	}
	flag, ok := shown.Document.Get("setup.chatgpt.outcomeUnknown").(bool)
	if !ok {
		return false, nil, errConversation
	}
	return flag, s.changed, nil
}
