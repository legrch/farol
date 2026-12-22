package capability

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/selection"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

// ContextTurn is an original text-only admitted exchange. It is correlation
// data, not a provider request, delivery ACK or account disclosure grant.
// Source text is retained only for this live owner; no historical restoration
// or permanent transcript database is introduced.
type ContextTurn struct {
	Binding                                                     turn.TurnBinding
	Prompt, Text, ProviderUserTurnID, ProviderReplyID, ResultID string
	Complete                                                    bool
}

type ContextSnapshot struct {
	Revision  uint64
	Selection selection.Selection
	Turns     []ContextTurn
}

// ContextLease is the lifecycle owner's pin of one original source. Its single
// callback runs under the owner's gate. Present reports a typed nil lease, which
// is an absent one.
type ContextLease interface {
	Present() bool
	WithCurrent(context.Context, func(ContextSnapshot) error) error
}
