package repo

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// LifecycleCodec owns the bytes of one conversation: the Responses frames it
// serves and the intents its digests bind.
type LifecycleCodec interface {
	// EncodeFrame writes one Responses frame.
	EncodeFrame(stream.ResponseEvent) ([]byte, error)
	// EncodeTurnIntent writes the intent of one new or followed turn.
	EncodeTurnIntent(EncodeTurnIntentParams) ([]byte, error)
}

type EncodeTurnIntentParams struct {
	Binding turn.TurnBinding
	Target  conversation.Target
	Prompt  string
}
