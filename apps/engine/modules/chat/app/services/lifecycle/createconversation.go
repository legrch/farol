package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// CreateConversationCommand is the first turn of a new saved conversation.
type CreateConversationCommand struct{ Input conversation.Input }

// CreateConversationResult accompanies an error too: a turn that was admitted
// but not queued stays owned by its caller.
type CreateConversationResult struct{ Conversation *Conversation }

func (s *Service) CreateConversation(ctx context.Context, cmd CreateConversationCommand) (*CreateConversationResult, error) {
	input := cmd.Input
	c, err := s.createConversation(ctx, input, conversation.Target{Mode: conversation.NewSaved, Required: input.Required, Selection: input.Selection, Resolution: input.Resolution}, nil, nil)
	if c == nil {
		return nil, err
	}
	return &CreateConversationResult{Conversation: c}, err
}
