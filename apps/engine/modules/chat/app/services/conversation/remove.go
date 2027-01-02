package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// RemoveCommand is the owner's reset.
type RemoveCommand struct{}

// RemoveResult is the conversation after the record is gone.
type RemoveResult struct {
	conversation.Known
	// Dismissed names the shared operation this removal gave up, or none.
	Dismissed string
}

// Remove forgets the conversation: the owner's reset.
func (s *Service) Remove(ctx context.Context, _ RemoveCommand) (*RemoveResult, error) {
	got, err := s.parts.Saved.Remove(ctx)
	if err != nil {
		return nil, err
	}
	return &RemoveResult{
		Known:     got.Known,
		Dismissed: got.Dismissed,
	}, nil
}
