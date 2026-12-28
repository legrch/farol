package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// Saved keeps what a finished task leaves of its conversation. Its failures say
// by their kind whether something may have been written.
type Saved interface {
	Retain(ctx context.Context, id string, outcome conversation.Outcome, page conversation.Shown) (conversation.Known, error)
}
