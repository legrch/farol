package capability

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// LifecycleCodec owns the bytes of one conversation: the Responses frames it
// serves and the intents its digests bind.
type LifecycleCodec interface {
	// Frame writes one Responses frame.
	Frame(stream.ResponseEvent) ([]byte, error)
	// TurnIntent writes the intent of one new or followed turn.
	TurnIntent(turn.TurnBinding, conversation.Target, string) ([]byte, error)
	// RetainedIntent writes the intent of a turn continued from a retained
	// predecessor.
	RetainedIntent(turn.TurnBinding, conversation.Target, string, HistoryPredecessorView) ([]byte, error)
}
