package codec

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// turnRecord has no tags: the journal already holds digests of these names. New
// and followed turns keep version 1.
type turnRecord struct {
	Version int
	Binding turn.TurnBinding
	Target  conversation.Target
	Prompt  string
}

func (Lifecycle) TurnIntent(binding turn.TurnBinding, target conversation.Target, prompt string) ([]byte, error) {
	return json.Marshal(turnRecord{1, binding, target, prompt})
}
