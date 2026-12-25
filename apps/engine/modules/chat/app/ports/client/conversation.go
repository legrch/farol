package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

// Shown is what the page of a finished task shows of its conversation: whether
// it is still there and the address it gave, nil for none.
type Shown struct {
	Routed  bool
	Address *string
}

// Known is what is known of the saved conversation after a change.
type Known struct {
	State, Continuity conversation.View
	Refusal           conversation.Refusal
}

// Saved keeps what a finished task leaves of its conversation. Its failures say
// by their kind whether something may have been written.
type Saved interface {
	Retain(ctx context.Context, id string, outcome conversation.Outcome, page Shown) (Known, error)
}
