package capability

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/ports/peer"
	"github.com/legrch/farol/modules/chat/domain/conversation"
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

// LifecycleCodec owns the bytes of one conversation: the Responses frames it
// serves, the intents its digests bind and the external caller's arguments,
// identity and output.
type LifecycleCodec interface {
	// Frame writes one Responses frame.
	Frame(ResponseEvent) ([]byte, error)
	// Object reports whether a caller's arguments are one JSON object.
	Object(arguments string) bool
	// CallerIdentity writes the caller scope as the call tag's digest binds it.
	CallerIdentity(peer.CallerScope) []byte
	// CallerOutput reads the text of a caller's output: one string, or a list
	// of text parts joined by newlines. It reports false for any other value
	// and for one whose decoding would lose a character.
	CallerOutput(raw []byte) (string, bool)
	// TurnIntent writes the intent of one new or followed turn.
	TurnIntent(turn.TurnBinding, conversation.Target, string) ([]byte, error)
	// RetainedIntent writes the intent of a turn continued from a retained
	// predecessor.
	RetainedIntent(turn.TurnBinding, conversation.Target, string, HistoryPredecessorView) ([]byte, error)
}
