package settings

import (
	"context"
	"errors"
)

var errConversation = errors.New("ChatGPT outcome unavailable")

// Observe observes the published ChatGPT outcome for a conversation reset. It
// takes the fact and its invalidation together. A caller waiting for
// its own gate can check freshness without calling back into Computer.
func (s *Capability) Observe(ctx context.Context) (unknown bool, changed <-chan struct{}, err error) {
	if s == nil {
		return false, nil, errConversation
	}
	s.mu.Lock()
	defer s.mu.Unlock()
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
