package lifecycle

import (
	"encoding/json"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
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

func (Codec) EncodeTurnIntent(p repoport.EncodeTurnIntentParams) ([]byte, error) {
	return json.Marshal(turnRecord{1, p.Binding, p.Target, p.Prompt})
}
