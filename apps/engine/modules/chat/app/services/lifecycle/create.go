package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// Create returns the admitted turn even when its queueing failed.
func (o Owner) Create(ctx context.Context, input conversation.Input) (*Conversation, error) {
	return o.createConversation(ctx, input, nil)
}
