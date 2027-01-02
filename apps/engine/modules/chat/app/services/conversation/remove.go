package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// RemoveConversationResult is the conversation after the record is gone.
type RemoveConversationResult struct {
	conversation.Known
	// Dismissed names the shared operation this removal gave up, or none.
	Dismissed string
}

// RemoveConversation forgets the conversation: the owner's reset.
func (s *Service) RemoveConversation(ctx context.Context) (*RemoveConversationResult, error) {
	got, err := s.parts.Saved.Remove(ctx)
	if err != nil {
		return nil, err
	}
	return &RemoveConversationResult{
		Known:     got.Known,
		Dismissed: got.Dismissed,
	}, nil
}
