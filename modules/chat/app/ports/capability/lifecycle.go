package capability

import (
	"github.com/legrch/farol/modules/chat/app/ports/peer"
	"github.com/legrch/farol/modules/chat/domain/conversation"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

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
