package repo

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
	TurnIntent(TurnIntentParams) ([]byte, error)
}

type TurnIntentParams struct {
	Binding turn.TurnBinding
	Target  conversation.Target
	Prompt  string
}
